// Package profiles keeps the list of machines (multi-machine profiles) and
// their secrets (connection key, session cookie). It is pure Go: storage and
// secret backends are interfaces so tests can use memory and the app can use
// files + the system credential store.
package profiles

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
)

// Status values shown on a machine card.
const (
	StatusUnknown     = "unknown"
	StatusOnline      = "online"
	StatusNeedsAuth   = "needs_auth"
	StatusRateLimited = "rate_limited"
	StatusOffline     = "offline"
)

// Machine is one computer's bridge execution service.
type Machine struct {
	ID         string                `json:"id"`
	Label      string                `json:"label,omitempty"`
	BaseURL    string                `json:"base_url"`
	AuthMode   bridgeclient.AuthMode `json:"auth_mode"`
	Platform   string                `json:"platform,omitempty"` // mac | windows | linux (see Platform* consts)
	HostName   string                `json:"host_name,omitempty"`
	HostSystem string                `json:"host_system,omitempty"`
	HostCustom bool                  `json:"host_custom,omitempty"`
	LastSeenAt int64                 `json:"last_seen_at,omitempty"` // unix milli
	LastStatus string                `json:"last_status,omitempty"`
	LastError  string                `json:"last_error,omitempty"`
	CreatedAt  int64                 `json:"created_at"`
	UpdatedAt  int64                 `json:"updated_at"`
}

// Device platform types: the editor asks for one so the list can show the
// matching default logo (a custom uploaded logo overrides it).
const (
	PlatformMac     = "mac"
	PlatformWindows = "windows"
	PlatformLinux   = "linux"
)

// NormalizePlatform maps a stored or submitted platform value onto one of
// PlatformMac / PlatformWindows / PlatformLinux, or "" when unknown (old
// records and unknown values fall back to the generic logo).
func NormalizePlatform(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case PlatformMac, "macos", "darwin", "osx", "mac os":
		return PlatformMac
	case PlatformWindows, "win", "win32", "windows10", "windows11":
		return PlatformWindows
	case PlatformLinux:
		return PlatformLinux
	}
	return ""
}

// DisplayName is the user label, then the machine's own host name, then the
// URL host name.
func (m Machine) DisplayName() string {
	if s := strings.TrimSpace(m.Label); s != "" {
		return s
	}
	if s := strings.TrimSpace(m.HostName); s != "" {
		return s
	}
	if h := bridgeclient.HostNameOf(m.BaseURL); h != "" {
		return h
	}
	return m.BaseURL
}

// SecondaryName is the system hostname when it differs from Name.
func (m Machine) SecondaryName() string {
	if m.HostSystem == "" || m.HostSystem == m.HostName {
		return ""
	}
	return m.HostSystem
}

// Store persists the non-secret machine list.
type Store interface {
	Load() ([]Machine, error)
	Save([]Machine) error
}

// DefaultStore is optionally implemented by a Store to persist the id of the
// default machine (the one opened when the app starts).
type DefaultStore interface {
	LoadDefault() (string, error)
	SaveDefault(id string) error
}

// LastUsedStore is optionally implemented by a Store to persist the id of the
// machine the app opened last (the one it returns to on the next launch). It
// is separate from DefaultStore: the default machine is an explicit user
// setting, while the last-used one follows the user's navigation.
type LastUsedStore interface {
	LoadLastUsedID() (string, error)
	SaveLastUsedID(id string) error
}

// SecretStore persists small secrets (connection key, session cookie).
// The app uses the system credential store (Android Keystore on Android);
// tests use MemorySecrets.
type SecretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

// ErrSecretNotFound is returned by SecretStore.Get when the key is absent.
var ErrSecretNotFound = errors.New("secret not found")

// Repo is the machine repository: a persisted list plus per-machine secrets.
type Repo struct {
	mu         sync.Mutex
	store      Store
	secrets    SecretStore
	machines   []Machine
	defaultID  string
	lastUsedID string
}

// NewRepo loads the machine list from store.
func NewRepo(store Store, secrets SecretStore) (*Repo, error) {
	if store == nil || secrets == nil {
		return nil, errors.New("profiles: store and secrets are required")
	}
	list, err := store.Load()
	if err != nil {
		return nil, err
	}
	clean := make([]Machine, 0, len(list))
	seen := map[string]bool{}
	for _, m := range list {
		m.ID = strings.TrimSpace(m.ID)
		m.BaseURL = strings.TrimSpace(m.BaseURL)
		if m.ID == "" || m.BaseURL == "" || seen[m.ID] {
			continue
		}
		if !m.AuthMode.Valid() {
			m.AuthMode = bridgeclient.AuthKey
		}
		m.Platform = NormalizePlatform(m.Platform)
		if m.LastStatus == "" {
			m.LastStatus = StatusUnknown
		}
		seen[m.ID] = true
		clean = append(clean, m)
	}
	repo := &Repo{store: store, secrets: secrets, machines: clean}
	if ds, ok := store.(DefaultStore); ok {
		if id, err := ds.LoadDefault(); err == nil && id != "" {
			for _, m := range clean {
				if m.ID == id {
					repo.defaultID = id
					break
				}
			}
		}
	}
	if ls, ok := store.(LastUsedStore); ok {
		if id, err := ls.LoadLastUsedID(); err == nil && id != "" {
			for _, m := range clean {
				if m.ID == id {
					repo.lastUsedID = id
					break
				}
			}
		}
	}
	return repo, nil
}

// DefaultID returns the id of the default machine ("" when none is set or it
// no longer exists).
func (r *Repo) DefaultID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.defaultID
}

// SetDefaultID persists the default machine id. An empty id clears it; a
// non-empty id must name an existing machine.
func (r *Repo) SetDefaultID(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	if id != "" {
		found := false
		for _, m := range r.machines {
			if m.ID == id {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("machine not found: %s", id)
		}
	}
	if ds, ok := r.store.(DefaultStore); ok {
		if err := ds.SaveDefault(id); err != nil {
			return err
		}
	}
	r.defaultID = id
	return nil
}

// LastUsedID returns the id of the machine opened last ("" when none is
// recorded or the stored machine no longer exists).
func (r *Repo) LastUsedID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastUsedID
}

// SetLastUsedID records the machine the app opened last and persists it. An
// empty id clears it; a non-empty id must name an existing machine. A failed
// save leaves the previous value.
func (r *Repo) SetLastUsedID(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	if id == r.lastUsedID {
		return nil
	}
	if id != "" {
		found := false
		for _, m := range r.machines {
			if m.ID == id {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("machine not found: %s", id)
		}
	}
	if ls, ok := r.store.(LastUsedStore); ok {
		if err := ls.SaveLastUsedID(id); err != nil {
			return err
		}
	}
	r.lastUsedID = id
	return nil
}

// StartupID returns the machine to open when the app starts: the last-used
// machine when it still exists, else the default machine ("" when neither is
// set or the stored ids no longer name an existing machine).
func (r *Repo) StartupID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range []string{r.lastUsedID, r.defaultID} {
		if id == "" {
			continue
		}
		for _, m := range r.machines {
			if m.ID == id {
				return id
			}
		}
	}
	return ""
}

// List returns a copy of the machines in display order (newest first is kept
// by insertion order: added machines are appended, so order is creation
// order; the app may sort).
func (r *Repo) List() []Machine {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Machine, len(r.machines))
	copy(out, r.machines)
	return out
}

// Move reorders the machine at index from to index to in display order and
// saves the list. Out-of-range indices and a no-op move are ignored; a failed
// save restores the previous order.
func (r *Repo) Move(from, to int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.machines)
	if from < 0 || from >= n || to < 0 || to >= n || from == to {
		return nil
	}
	prev := make([]Machine, n)
	copy(prev, r.machines)
	m := r.machines[from]
	if from < to {
		copy(r.machines[from:to], r.machines[from+1:to+1])
	} else {
		copy(r.machines[to+1:from+1], r.machines[to:from])
	}
	r.machines[to] = m
	if err := r.saveLocked(); err != nil {
		copy(r.machines, prev)
		return err
	}
	return nil
}

// Get returns one machine by id.
func (r *Repo) Get(id string) (Machine, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.machines {
		if m.ID == id {
			return m, true
		}
	}
	return Machine{}, false
}

// Add appends a new machine (assigning ID/timestamps) and saves.
func (r *Repo) Add(m Machine) (Machine, error) {
	now := time.Now().UnixMilli()
	m.ID = newID()
	if !m.AuthMode.Valid() {
		m.AuthMode = bridgeclient.AuthKey
	}
	m.Platform = NormalizePlatform(m.Platform)
	if m.LastStatus == "" {
		m.LastStatus = StatusUnknown
	}
	m.CreatedAt = now
	m.UpdatedAt = now
	r.mu.Lock()
	defer r.mu.Unlock()
	r.machines = append(r.machines, m)
	if err := r.saveLocked(); err != nil {
		r.machines = r.machines[:len(r.machines)-1]
		return Machine{}, err
	}
	return m, nil
}

// Update replaces a machine (matched by ID) and saves. CreatedAt is preserved.
func (r *Repo) Update(m Machine) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.machines {
		if r.machines[i].ID == m.ID {
			m.CreatedAt = r.machines[i].CreatedAt
			m.UpdatedAt = time.Now().UnixMilli()
			m.Platform = NormalizePlatform(m.Platform)
			old := r.machines[i]
			r.machines[i] = m
			if err := r.saveLocked(); err != nil {
				r.machines[i] = old
				return err
			}
			return nil
		}
	}
	return fmt.Errorf("machine not found: %s", m.ID)
}

// Remove deletes a machine and its secrets.
func (r *Repo) Remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := -1
	for i := range r.machines {
		if r.machines[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("machine not found: %s", id)
	}
	removed := r.machines[idx]
	r.machines = append(r.machines[:idx:idx], r.machines[idx+1:]...)
	if err := r.saveLocked(); err != nil {
		r.machines = append(r.machines[:idx:idx], append([]Machine{removed}, r.machines[idx:]...)...)
		return err
	}
	if r.defaultID == id {
		if ds, ok := r.store.(DefaultStore); ok {
			_ = ds.SaveDefault("")
		}
		r.defaultID = ""
	}
	if r.lastUsedID == id {
		if ls, ok := r.store.(LastUsedStore); ok {
			_ = ls.SaveLastUsedID("")
		}
		r.lastUsedID = ""
	}
	_ = r.secrets.Delete(secretKeyName(id))
	_ = r.secrets.Delete(secretCookieName(id))
	return nil
}

// SortByCreatedDesc reorders the in-memory list (newest first) and saves.
func (r *Repo) SortByCreatedDesc() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	sort.SliceStable(r.machines, func(i, j int) bool { return r.machines[i].CreatedAt > r.machines[j].CreatedAt })
	return r.saveLocked()
}

func (r *Repo) saveLocked() error {
	cp := make([]Machine, len(r.machines))
	copy(cp, r.machines)
	return r.store.Save(cp)
}

// Key returns the saved connection key ("" when absent).
func (r *Repo) Key(id string) string {
	data, err := r.secrets.Get(secretKeyName(id))
	if err != nil {
		return ""
	}
	return string(data)
}

// SetKey stores (or clears, when key is empty) the connection key.
func (r *Repo) SetKey(id, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return r.secrets.Delete(secretKeyName(id))
	}
	return r.secrets.Set(secretKeyName(id), []byte(key))
}

// Cookie returns the saved session cookie of a machine.
func (r *Repo) Cookie(id string) (bridgeclient.CookieRecord, bool) {
	data, err := r.secrets.Get(secretCookieName(id))
	if err != nil || len(data) == 0 {
		return bridgeclient.CookieRecord{}, false
	}
	var rec bridgeclient.CookieRecord
	if err := jsonUnmarshal(data, &rec); err != nil || rec.Value == "" {
		return bridgeclient.CookieRecord{}, false
	}
	return rec, true
}

// SetCookie stores the session cookie of a machine. Empty value deletes it.
func (r *Repo) SetCookie(id string, rec bridgeclient.CookieRecord) error {
	if strings.TrimSpace(rec.Value) == "" {
		return r.secrets.Delete(secretCookieName(id))
	}
	raw, err := jsonMarshal(rec)
	if err != nil {
		return err
	}
	return r.secrets.Set(secretCookieName(id), raw)
}

// ClearCredentials deletes the key and cookie of one machine.
func (r *Repo) ClearCredentials(id string) error {
	var firstErr error
	if err := r.secrets.Delete(secretKeyName(id)); err != nil && firstErr == nil {
		firstErr = err
	}
	if err := r.secrets.Delete(secretCookieName(id)); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// ClearAllCredentials deletes every machine's key and cookie, and resets
// their saved status to needs_auth.
func (r *Repo) ClearAllCredentials() error {
	r.mu.Lock()
	ids := make([]string, 0, len(r.machines))
	for i := range r.machines {
		ids = append(ids, r.machines[i].ID)
		r.machines[i].LastStatus = StatusNeedsAuth
		r.machines[i].LastError = "已清除保存的凭据"
		r.machines[i].UpdatedAt = time.Now().UnixMilli()
	}
	_ = r.saveLocked()
	r.mu.Unlock()
	var firstErr error
	for _, id := range ids {
		if e := r.secrets.Delete(secretKeyName(id)); e != nil && firstErr == nil {
			firstErr = e
		}
		if e := r.secrets.Delete(secretCookieName(id)); e != nil && firstErr == nil {
			firstErr = e
		}
	}
	return firstErr
}

// MarkStatus updates the transient status fields and saves when changed.
// It is a convenience for the status monitor.
func (r *Repo) MarkStatus(id string, status, lastError string, host bridgeclient.Host, seenAt int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.machines {
		if r.machines[i].ID != id {
			continue
		}
		m := &r.machines[i]
		changed := m.LastStatus != status || m.LastError != lastError
		m.LastStatus = status
		m.LastError = lastError
		if seenAt > 0 {
			m.LastSeenAt = seenAt
		}
		if host.Name != "" || host.System != "" {
			if m.HostName != host.Name || m.HostSystem != host.System || m.HostCustom != host.Custom {
				m.HostName = host.Name
				m.HostSystem = host.System
				m.HostCustom = host.Custom
				changed = true
			}
		}
		if !changed {
			return nil
		}
		m.UpdatedAt = time.Now().UnixMilli()
		return r.saveLocked()
	}
	return nil
}

func secretKeyName(id string) string    { return "machine." + id + ".key" }
func secretCookieName(id string) string { return "machine." + id + ".cookie" }

// newID returns a random UUID v4 string.
func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "m_" + hex.EncodeToString([]byte(time.Now().String()))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
