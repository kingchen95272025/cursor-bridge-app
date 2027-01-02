package profiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileStore keeps the machine list in one JSON file (0600) with atomic
// replacement. A missing file is an empty list; a corrupt file is an error
// (never silently reset, so a user's machine list is not lost).
type FileStore struct {
	Path string
}

type filePayload struct {
	Version  int       `json:"version"`
	Machines []Machine `json:"machines"`
}

// Load reads the JSON file.
func (s *FileStore) Load() ([]Machine, error) {
	if s == nil || s.Path == "" {
		return nil, errors.New("profiles: empty store path")
	}
	raw, err := os.ReadFile(s.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取机器列表失败: %w", err)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var payload filePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("机器列表文件损坏（%s）: %w", s.Path, err)
	}
	return payload.Machines, nil
}

// Save writes the JSON file atomically (temp file in the same directory, then
// rename).
func (s *FileStore) Save(machines []Machine) error {
	if s == nil || s.Path == "" {
		return errors.New("profiles: empty store path")
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	if machines == nil {
		machines = []Machine{}
	}
	raw, err := json.MarshalIndent(filePayload{Version: 1, Machines: machines}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".machines-*.json")
	if err != nil {
		return fmt.Errorf("写入机器列表失败: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return fmt.Errorf("写入机器列表失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("写入机器列表失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("写入机器列表失败: %w", err)
	}
	_ = os.Chmod(tmpName, 0o600)
	if err := os.Rename(tmpName, s.Path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("保存机器列表失败: %w", err)
	}
	return nil
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func jsonUnmarshal(raw []byte, v any) error { return json.Unmarshal(raw, v) }

// defaultPath is the small file beside machines.json holding the default
// machine id.
func (s *FileStore) defaultPath() string { return s.Path + ".default" }

// lastUsedPath is the small file beside machines.json holding the id of the
// machine opened last.
func (s *FileStore) lastUsedPath() string { return s.Path + ".lastused" }

// LoadDefault reads the default machine id ("" when absent).
func (s *FileStore) LoadDefault() (string, error) { return s.loadSidecar(s.defaultPath()) }

// SaveDefault writes (or removes, for "" or a blank id) the default machine id.
func (s *FileStore) SaveDefault(id string) error { return s.saveSidecar(s.defaultPath(), id) }

// LoadLastUsedID reads the last-used machine id ("" when absent).
func (s *FileStore) LoadLastUsedID() (string, error) { return s.loadSidecar(s.lastUsedPath()) }

// SaveLastUsedID writes (or removes, for "" or a blank id) the last-used
// machine id.
func (s *FileStore) SaveLastUsedID(id string) error { return s.saveSidecar(s.lastUsedPath(), id) }

// loadSidecar reads one sidecar id file. A missing file is no record and an
// oversized value counts as absent, so a damaged sidecar never breaks the app
// start (an id that no longer names a machine is dropped by NewRepo too).
func (s *FileStore) loadSidecar(path string) (string, error) {
	if s == nil || s.Path == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	id := strings.TrimSpace(string(raw))
	if len(id) > 128 {
		return "", nil
	}
	return id, nil
}

// saveSidecar writes (or removes, for "" or a blank id) one sidecar id file.
func (s *FileStore) saveSidecar(path, id string) error {
	if s == nil || s.Path == "" {
		return errors.New("profiles: empty store path")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(id), 0o600); err != nil {
		return err
	}
	return nil
}
