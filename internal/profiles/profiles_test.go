package profiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
)

func newTestRepo(t *testing.T) (*Repo, *MemoryStore, *MemorySecrets) {
	t.Helper()
	store := NewMemoryStore()
	secrets := NewMemorySecrets()
	repo, err := NewRepo(store, secrets)
	if err != nil {
		t.Fatal(err)
	}
	return repo, store, secrets
}

func TestRepoCRUDAndSecrets(t *testing.T) {
	repo, _, secrets := newTestRepo(t)
	m, err := repo.Add(Machine{Label: "书房电脑", BaseURL: "https://cursor.example.com", AuthMode: bridgeclient.AuthKeyTOTP})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID == "" || m.CreatedAt == 0 {
		t.Fatalf("Add did not assign id/timestamps: %+v", m)
	}
	if err := repo.SetKey(m.ID, "k-0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if got := repo.Key(m.ID); got != "k-0123456789abcdef" {
		t.Fatalf("Key = %q", got)
	}
	if !secrets.Has(secretKeyName(m.ID)) {
		t.Fatal("key not stored in secret store")
	}
	rec := bridgeclient.CookieRecord{Value: "ek_x.hmac", ExpiresAt: 1700000000000, Origin: "https://cursor.example.com"}
	if err := repo.SetCookie(m.ID, rec); err != nil {
		t.Fatal(err)
	}
	gotCookie, ok := repo.Cookie(m.ID)
	if !ok || gotCookie.Value != rec.Value || gotCookie.Origin != rec.Origin {
		t.Fatalf("Cookie = %+v ok=%v", gotCookie, ok)
	}
	if !secrets.Has(secretCookieName(m.ID)) {
		t.Fatal("cookie not stored in secret store")
	}
	// Update keeps CreatedAt and persists host identity.
	m.Label = "新名字"
	m.HostName = "书房电脑"
	m.HostSystem = "desk"
	if err := repo.Update(m); err != nil {
		t.Fatal(err)
	}
	list := repo.List()
	if len(list) != 1 || list[0].Label != "新名字" || list[0].CreatedAt != m.CreatedAt {
		t.Fatalf("List after update = %+v", list)
	}
	if got := list[0].DisplayName(); got != "新名字" {
		t.Fatalf("DisplayName = %q", got)
	}
	if got := list[0].SecondaryName(); got != "desk" {
		t.Fatalf("SecondaryName = %q", got)
	}
	// Remove clears secrets.
	if err := repo.Remove(m.ID); err != nil {
		t.Fatal(err)
	}
	if len(repo.List()) != 0 {
		t.Fatal("machine not removed")
	}
	if secrets.Has(secretKeyName(m.ID)) || secrets.Has(secretCookieName(m.ID)) {
		t.Fatal("secrets not deleted with machine")
	}
}

func TestMarkStatusAndClearAllCredentials(t *testing.T) {
	repo, _, _ := newTestRepo(t)
	m, _ := repo.Add(Machine{BaseURL: "https://a.example.com", AuthMode: bridgeclient.AuthKey})
	if err := repo.SetKey(m.ID, "secret-key"); err != nil {
		t.Fatal(err)
	}
	host := bridgeclient.Host{Name: "书房电脑", System: "desk", Custom: true}
	if err := repo.MarkStatus(m.ID, StatusOnline, "", host, 12345); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.Get(m.ID)
	if got.LastStatus != StatusOnline || got.HostName != "书房电脑" || got.HostCustom != true || got.LastSeenAt != 12345 {
		t.Fatalf("after MarkStatus = %+v", got)
	}
	if err := repo.ClearAllCredentials(); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.Get(m.ID)
	if got.LastStatus != StatusNeedsAuth {
		t.Fatalf("status after clear = %q", got.LastStatus)
	}
	if repo.Key(m.ID) != "" {
		t.Fatal("key not cleared")
	}
}

func TestFileStoreRoundTripAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "machines.json")
	repo, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	m, err := repo.Add(Machine{BaseURL: "https://b.example.com", AuthMode: bridgeclient.AuthTOTP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("store file not written: %v", err)
	}
	// A new repo loads the same machine.
	repo2, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	list := repo2.List()
	if len(list) != 1 || list[0].ID != m.ID || list[0].BaseURL != "https://b.example.com" || list[0].AuthMode != bridgeclient.AuthTOTP {
		t.Fatalf("reloaded = %+v", list)
	}
	// Corrupt file is an error, not silently empty.
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets()); err == nil {
		t.Fatal("expected corrupt store error")
	}
	// Missing file is an empty list.
	repo3, err := NewRepo(&FileStore{Path: filepath.Join(dir, "missing.json")}, NewMemorySecrets())
	if err != nil || len(repo3.List()) != 0 {
		t.Fatalf("missing store = %v, err=%v", repo3, err)
	}
}

func TestDisplayNameFallbacks(t *testing.T) {
	m := Machine{BaseURL: "https://tunnel.example.com"}
	if m.DisplayName() != "tunnel.example.com" {
		t.Fatalf("DisplayName = %q", m.DisplayName())
	}
	m.HostName = "Windows"
	if m.DisplayName() != "Windows" {
		t.Fatalf("DisplayName with host = %q", m.DisplayName())
	}
	if m.SecondaryName() != "" {
		t.Fatalf("SecondaryName = %q", m.SecondaryName())
	}
	m.HostSystem = "WIN-ABC"
	if m.SecondaryName() != "WIN-ABC" {
		t.Fatalf("SecondaryName = %q", m.SecondaryName())
	}
}

func TestDefaultMachinePersist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "machines.json")
	store := &FileStore{Path: path}
	repo, err := NewRepo(store, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := repo.Add(Machine{Label: "A", BaseURL: "https://a.example.com"})
	b, _ := repo.Add(Machine{Label: "B", BaseURL: "https://b.example.com"})
	if repo.DefaultID() != "" {
		t.Fatalf("default initially = %q", repo.DefaultID())
	}
	if err := repo.SetDefaultID("missing-id"); err == nil {
		t.Fatal("expected error for unknown default")
	}
	if err := repo.SetDefaultID(b.ID); err != nil {
		t.Fatal(err)
	}
	if repo.DefaultID() != b.ID {
		t.Fatalf("default = %q, want %q", repo.DefaultID(), b.ID)
	}
	// A new repo on the same files reads the default back.
	repo2, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if repo2.DefaultID() != b.ID {
		t.Fatalf("reloaded default = %q, want %q", repo2.DefaultID(), b.ID)
	}
	// Removing the default machine clears it.
	if err := repo.Remove(b.ID); err != nil {
		t.Fatal(err)
	}
	if repo.DefaultID() != "" {
		t.Fatalf("default after remove = %q", repo.DefaultID())
	}
	repo3, _ := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if repo3.DefaultID() != "" {
		t.Fatalf("reloaded default after remove = %q", repo3.DefaultID())
	}
	// A default id pointing at a machine that no longer exists is ignored.
	repo3.SetDefaultID(a.ID)
	_ = os.Remove(path)
	repo4, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if repo4.DefaultID() != "" {
		t.Fatalf("stale default accepted: %q", repo4.DefaultID())
	}
}

func TestSortByCreatedDesc(t *testing.T) {
	repo, store, _ := newTestRepo(t)
	a, _ := repo.Add(Machine{BaseURL: "https://a.example.com"})
	b, _ := repo.Add(Machine{BaseURL: "https://b.example.com"})
	// MemoryStore records saves; SortByCreatedDesc should save newest first.
	a.CreatedAt = 200
	b.CreatedAt = 100
	// Update writes current list; manually adjust list through a new repo.
	_ = store.Save([]Machine{a, b})
	repo2, err := NewRepo(store, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if err := repo2.SortByCreatedDesc(); err != nil {
		t.Fatal(err)
	}
	list := repo2.List()
	if len(list) != 2 || list[0].ID != a.ID || list[1].ID != b.ID {
		t.Fatalf("sorted = %+v", list)
	}
}

func TestRepoMoveOrderAndPersist(t *testing.T) {
	repo, store, _ := newTestRepo(t)
	var ids []string
	for _, name := range []string{"A", "B", "C", "D"} {
		m, err := repo.Add(Machine{Label: name, BaseURL: "https://" + name + ".example.com", AuthMode: bridgeclient.AuthKey})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	if err := repo.SetDefaultID(ids[1]); err != nil {
		t.Fatal(err)
	}
	labels := func(r *Repo) string {
		var s string
		for _, m := range r.List() {
			s += m.Label
		}
		return s
	}
	// Move to a later index: the moved machine takes the target slot.
	if err := repo.Move(0, 2); err != nil {
		t.Fatal(err)
	}
	if got := labels(repo); got != "BCAD" {
		t.Fatalf("after Move(0,2) = %q", got)
	}
	// Move to an earlier index.
	if err := repo.Move(3, 1); err != nil {
		t.Fatal(err)
	}
	if got := labels(repo); got != "BDCA" {
		t.Fatalf("after Move(3,1) = %q", got)
	}
	// The default machine is by id, not by position.
	if repo.DefaultID() != ids[1] {
		t.Fatalf("default = %q", repo.DefaultID())
	}
	// Out of range and no-op moves leave the order alone.
	for _, mv := range [][2]int{{-1, 0}, {0, 9}, {4, 0}, {2, 2}} {
		if err := repo.Move(mv[0], mv[1]); err != nil {
			t.Fatalf("Move(%d,%d): %v", mv[0], mv[1], err)
		}
	}
	if got := labels(repo); got != "BDCA" {
		t.Fatalf("after no-op moves = %q", got)
	}
	// The new order survives a reload from the store.
	reloaded, err := NewRepo(store, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if got := labels(reloaded); got != "BDCA" {
		t.Fatalf("reloaded order = %q", got)
	}
}

func TestLastUsedMachinePersistAndStartup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "machines.json")
	repo, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := repo.Add(Machine{Label: "A", BaseURL: "https://a.example.com"})
	b, _ := repo.Add(Machine{Label: "B", BaseURL: "https://b.example.com"})
	// With no record at all there is nothing to open.
	if repo.LastUsedID() != "" || repo.StartupID() != "" {
		t.Fatalf("initial lastUsed=%q startup=%q", repo.LastUsedID(), repo.StartupID())
	}
	// Without a last-used record the startup device is the default one.
	if err := repo.SetDefaultID(a.ID); err != nil {
		t.Fatal(err)
	}
	if got := repo.StartupID(); got != a.ID {
		t.Fatalf("startup with default only = %q, want %q", got, a.ID)
	}
	// Switching to another device records it; the last-used device wins over
	// the default one.
	if err := repo.SetLastUsedID(b.ID); err != nil {
		t.Fatal(err)
	}
	if repo.LastUsedID() != b.ID || repo.StartupID() != b.ID {
		t.Fatalf("lastUsed=%q startup=%q, want %q", repo.LastUsedID(), repo.StartupID(), b.ID)
	}
	// Unknown ids are rejected and leave the previous record alone.
	if err := repo.SetLastUsedID("missing-id"); err == nil {
		t.Fatal("expected error for an unknown last-used machine")
	}
	if repo.LastUsedID() != b.ID || repo.StartupID() != b.ID {
		t.Fatalf("after rejected write lastUsed=%q startup=%q", repo.LastUsedID(), repo.StartupID())
	}
	// A restarted repo on the same files restores the last-used device while
	// the explicit default setting stays untouched.
	repo2, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if repo2.LastUsedID() != b.ID || repo2.StartupID() != b.ID {
		t.Fatalf("reloaded lastUsed=%q startup=%q, want %q", repo2.LastUsedID(), repo2.StartupID(), b.ID)
	}
	if repo2.DefaultID() != a.ID {
		t.Fatalf("reloaded default = %q, want %q", repo2.DefaultID(), a.ID)
	}
	// Removing the last-used machine clears the record and falls back to the
	// default device.
	if err := repo2.Remove(b.ID); err != nil {
		t.Fatal(err)
	}
	if repo2.LastUsedID() != "" || repo2.StartupID() != a.ID {
		t.Fatalf("after remove lastUsed=%q startup=%q, want default %q", repo2.LastUsedID(), repo2.StartupID(), a.ID)
	}
	repo3, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if repo3.LastUsedID() != "" || repo3.StartupID() != a.ID {
		t.Fatalf("reloaded after remove lastUsed=%q startup=%q", repo3.LastUsedID(), repo3.StartupID())
	}
	// Clearing the record explicitly persists as well.
	if err := repo3.SetLastUsedID(a.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo3.SetLastUsedID(""); err != nil {
		t.Fatal(err)
	}
	repo4, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if repo4.LastUsedID() != "" || repo4.StartupID() != a.ID {
		t.Fatalf("after clear lastUsed=%q startup=%q", repo4.LastUsedID(), repo4.StartupID())
	}
}

func TestLastUsedMachineMemoryStoreAndFallbacks(t *testing.T) {
	repo, store, _ := newTestRepo(t)
	a, _ := repo.Add(Machine{Label: "A", BaseURL: "https://a.example.com"})
	b, _ := repo.Add(Machine{Label: "B", BaseURL: "https://b.example.com"})
	if repo.StartupID() != "" {
		t.Fatalf("startup without default or last used = %q", repo.StartupID())
	}
	if err := repo.SetDefaultID(a.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetLastUsedID(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetLastUsedID(b.ID); err != nil { // same id is a no-op
		t.Fatalf("repeat SetLastUsedID: %v", err)
	}
	// The memory store keeps the record for a new repo.
	repo2, err := NewRepo(store, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if repo2.LastUsedID() != b.ID || repo2.StartupID() != b.ID {
		t.Fatalf("reloaded lastUsed=%q startup=%q", repo2.LastUsedID(), repo2.StartupID())
	}
	// A stored last-used id that no longer names a machine falls back to the
	// default (the store may outlive the repo that validated it).
	_ = repo2.Remove(b.ID)
	if err := store.SaveLastUsedID("gone-id"); err != nil {
		t.Fatal(err)
	}
	repo3, err := NewRepo(store, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if repo3.LastUsedID() != "" || repo3.StartupID() != a.ID {
		t.Fatalf("stale lastUsed accepted: lastUsed=%q startup=%q", repo3.LastUsedID(), repo3.StartupID())
	}
}

func TestLastUsedSidecarCompatAndFaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "machines.json")
	repo, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := repo.Add(Machine{Label: "A", BaseURL: "https://a.example.com"})
	b, _ := repo.Add(Machine{Label: "B", BaseURL: "https://b.example.com"})
	if err := repo.SetDefaultID(b.ID); err != nil {
		t.Fatal(err)
	}
	lastUsedFile := path + ".lastused"
	// Old data: machines.json plus a .default sidecar, no last-used sidecar.
	if _, err := os.Stat(lastUsedFile); !os.IsNotExist(err) {
		t.Fatalf("unexpected last-used sidecar: %v", err)
	}
	old, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if old.LastUsedID() != "" || old.StartupID() != b.ID {
		t.Fatalf("old data lastUsed=%q startup=%q, want default %q", old.LastUsedID(), old.StartupID(), b.ID)
	}
	// A last-used id that no longer names a machine is ignored.
	if err := os.WriteFile(lastUsedFile, []byte("gone-id\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if stale.LastUsedID() != "" || stale.StartupID() != b.ID {
		t.Fatalf("stale lastUsed=%q startup=%q", stale.LastUsedID(), stale.StartupID())
	}
	// An oversized sidecar counts as no record.
	if err := os.WriteFile(lastUsedFile, []byte(strings.Repeat("x", 200)), 0o600); err != nil {
		t.Fatal(err)
	}
	over, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if over.LastUsedID() != "" || over.StartupID() != b.ID {
		t.Fatalf("oversized lastUsed=%q startup=%q", over.LastUsedID(), over.StartupID())
	}
	// A damaged (binary) sidecar neither breaks the load nor wins.
	if err := os.WriteFile(lastUsedFile, []byte("\x00\xff\xfe"), 0o600); err != nil {
		t.Fatal(err)
	}
	garbled, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if garbled.LastUsedID() != "" || garbled.StartupID() != b.ID {
		t.Fatalf("garbled lastUsed=%q startup=%q", garbled.LastUsedID(), garbled.StartupID())
	}
	// A recorded id with surrounding whitespace is read back trimmed.
	if err := os.WriteFile(lastUsedFile, []byte(" "+a.ID+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixed, err := NewRepo(&FileStore{Path: path}, NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if fixed.LastUsedID() != a.ID || fixed.StartupID() != a.ID {
		t.Fatalf("fixed lastUsed=%q startup=%q, want %q", fixed.LastUsedID(), fixed.StartupID(), a.ID)
	}
}
