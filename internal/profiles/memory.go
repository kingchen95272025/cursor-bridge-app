package profiles

import "sync"

// MemoryStore is an in-memory Store for tests and desktop/dev fallbacks.
type MemoryStore struct {
	mu         sync.Mutex
	machines   []Machine
	saveErr    error
	defaultID  string
	lastUsedID string
}

// NewMemoryStore creates an empty store.
func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

// Load returns a copy of the stored machines.
func (s *MemoryStore) Load() ([]Machine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Machine, len(s.machines))
	copy(out, s.machines)
	return out, nil
}

// Save replaces the stored machines.
func (s *MemoryStore) Save(machines []Machine) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.machines = make([]Machine, len(machines))
	copy(s.machines, machines)
	return nil
}

// LoadDefault returns the stored default machine id.
func (s *MemoryStore) LoadDefault() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.defaultID, nil
}

// SaveDefault stores the default machine id.
func (s *MemoryStore) SaveDefault(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaultID = id
	return nil
}

// LoadLastUsedID returns the stored last-used machine id.
func (s *MemoryStore) LoadLastUsedID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastUsedID, nil
}

// SaveLastUsedID stores the last-used machine id.
func (s *MemoryStore) SaveLastUsedID(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastUsedID = id
	return nil
}

// MemorySecrets is an in-memory SecretStore for tests.
type MemorySecrets struct {
	mu   sync.Mutex
	data map[string][]byte
}

// NewMemorySecrets creates an empty secret store.
func NewMemorySecrets() *MemorySecrets { return &MemorySecrets{data: map[string][]byte{}} }

// Get returns a copy of the secret.
func (s *MemorySecrets) Get(key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[key]
	if !ok {
		return nil, ErrSecretNotFound
	}
	out := make([]byte, len(v))
	copy(out, v)
	return out, nil
}

// Set stores a copy of the secret.
func (s *MemorySecrets) Set(key string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]byte, len(value))
	copy(cp, value)
	s.data[key] = cp
	return nil
}

// Delete removes the secret.
func (s *MemorySecrets) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, key)
	return nil
}

// Has reports whether a secret is present (tests).
func (s *MemorySecrets) Has(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.data[key]
	return ok
}
