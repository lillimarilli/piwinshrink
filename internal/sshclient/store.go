package sshclient

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const HostsFileName = "piwinshrink-hosts.json"

// HostProfile represents a saved Raspberry Pi SSH login stored in piwinshrink-hosts.json.
type HostProfile struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	Username       string `json:"username"`
	AuthType       string `json:"authType"` // "password" or "key"
	Password       string `json:"password,omitempty"`
	PrivateKeyPath string `json:"privateKeyPath,omitempty"`
}

// Store manages saved SSH connections inside a simple JSON file in the launch directory.
type Store struct {
	mu       sync.Mutex
	baseDir  string
	filePath string
}

// LaunchDir returns the directory from which the application was started.
// If Windows "Run as administrator" set CWD to C:\Windows\System32, it falls back to the .exe directory.
func LaunchDir() string {
	cwd, err := os.Getwd()
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	sys32 := filepath.Join(sysRoot, "System32")

	if err == nil && cwd != "" && !strings.EqualFold(filepath.Clean(cwd), filepath.Clean(sys32)) {
		return cwd
	}
	if exe, eErr := os.Executable(); eErr == nil {
		return filepath.Dir(exe)
	}
	if cwd != "" {
		return cwd
	}
	return "."
}

// NewStore creates a host profile store rooted at baseDir (or LaunchDir() if empty).
func NewStore(baseDir string) *Store {
	if strings.TrimSpace(baseDir) == "" {
		baseDir = LaunchDir()
	}
	return &Store{
		baseDir:  baseDir,
		filePath: filepath.Join(baseDir, HostsFileName),
	}
}

func (s *Store) BaseDir() string  { return s.baseDir }
func (s *Store) FilePath() string { return s.filePath }

// ResolveKeyPath resolves a relative key path (like "ssh_keys\pi_ed25519") against the store's launch directory.
func (s *Store) ResolveKeyPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(s.baseDir, p)
}

// List reads all saved SSH host profiles from piwinshrink-hosts.json.
func (s *Store) List() ([]HostProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readUnlocked()
}

func (s *Store) readUnlocked() ([]HostProfile, error) {
	b, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []HostProfile{}, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return []HostProfile{}, nil
	}
	var list []HostProfile
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (s *Store) writeUnlocked(list []HostProfile) error {
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.filePath, b, 0o600)
}

// Upsert adds a new SSH host profile or updates an existing one by ID.
func (s *Store) Upsert(prof HostProfile) (HostProfile, []HostProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prof.Host = strings.TrimSpace(prof.Host)
	prof.Name = strings.TrimSpace(prof.Name)
	prof.Username = strings.TrimSpace(prof.Username)
	if prof.Host == "" {
		return prof, nil, errors.New("bitte Hostname oder IP-Adresse angeben (z. B. raspberrypi.local)")
	}
	if prof.Port <= 0 || prof.Port > 65535 {
		prof.Port = 22
	}
	if prof.Username == "" {
		prof.Username = "pi"
	}
	if prof.Name == "" {
		prof.Name = prof.Username + "@" + prof.Host
	}
	if prof.AuthType != "key" {
		prof.AuthType = "password"
	}

	// Store key paths located inside baseDir as clean relative paths for portability
	if prof.PrivateKeyPath != "" && filepath.IsAbs(prof.PrivateKeyPath) {
		if rel, rErr := filepath.Rel(s.baseDir, prof.PrivateKeyPath); rErr == nil && !strings.HasPrefix(rel, "..") {
			prof.PrivateKeyPath = rel
		}
	}

	list, err := s.readUnlocked()
	if err != nil {
		list = []HostProfile{}
	}

	if strings.TrimSpace(prof.ID) == "" {
		var rnd [6]byte
		_, _ = rand.Read(rnd[:])
		prof.ID = hex.EncodeToString(rnd[:])
		list = append(list, prof)
	} else {
		updated := false
		for i := range list {
			if list[i].ID == prof.ID {
				list[i] = prof
				updated = true
				break
			}
		}
		if !updated {
			list = append(list, prof)
		}
	}

	if err := s.writeUnlocked(list); err != nil {
		return prof, nil, err
	}
	return prof, list, nil
}

// Delete removes a saved SSH host profile by ID from piwinshrink-hosts.json.
func (s *Store) Delete(id string) ([]HostProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readUnlocked()
	if err != nil {
		return nil, err
	}
	filtered := make([]HostProfile, 0, len(list))
	for _, it := range list {
		if it.ID != id {
			filtered = append(filtered, it)
		}
	}
	if err := s.writeUnlocked(filtered); err != nil {
		return nil, err
	}
	return filtered, nil
}
