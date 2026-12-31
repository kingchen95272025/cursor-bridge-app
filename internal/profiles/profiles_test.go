package profiles

import (
	"os"
	"path/filepath"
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
