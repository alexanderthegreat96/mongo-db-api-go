// Package apikeys stores named API keys in a JSON file.
//
// Only a SHA-256 hash of each key is kept. The keys are long and random, so a
// plain hash is enough: they cannot be guessed from it.
package apikeys

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	hashPrefix    = "sha256:"
	minKeyLength  = 16
	maxNameLength = 64
	lockTimeout   = 3 * time.Second
)

var (
	ErrNotFound = errors.New("no API key with that name")
	ErrExists   = errors.New("an API key with that name already exists")
)

// Key is one entry of the file.
type Key struct {
	Name      string    `json:"name"`
	Hash      string    `json:"key"`
	Hint      string    `json:"hint"` // last characters, to recognise a key
	CreatedAt time.Time `json:"created_at"`
}

type document struct {
	Keys []Key `json:"keys"`
}

// Store reads and writes the file. It notices changes made by other
// processes, so keys can be managed while the server is running.
type Store struct {
	path string

	mu      sync.Mutex
	modTime time.Time
	size    int64
	byHash  map[string]string
}

func Open(path string) *Store {
	return &Store{path: path}
}

func (s *Store) Path() string { return s.path }

// Lookup returns the name belonging to a key.
func (s *Store) Lookup(key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return "", false, err
	}
	name, ok := s.byHash[hash(key)]
	return name, ok, nil
}

// List returns all entries sorted by name.
func (s *Store) List() ([]Key, error) {
	doc, err := s.read()
	if err != nil {
		return nil, err
	}
	slices.SortFunc(doc.Keys, func(a, b Key) int { return strings.Compare(a.Name, b.Name) })
	return doc.Keys, nil
}

// Add stores a key under a name and returns the key. An empty key means that
// a random one is generated.
func (s *Store) Add(name, key string) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	if key == "" {
		random := make([]byte, 32)
		if _, err := rand.Read(random); err != nil {
			return "", err
		}
		key = hex.EncodeToString(random)
	}
	if len(key) < minKeyLength {
		return "", fmt.Errorf("the key must have at least %d characters", minKeyLength)
	}
	if strings.TrimSpace(key) != key {
		return "", errors.New("the key must not start or end with whitespace")
	}

	return key, s.update(func(doc *document) error {
		for _, existing := range doc.Keys {
			if existing.Name == name {
				return ErrExists
			}
			if existing.Hash == hash(key) {
				return fmt.Errorf("this key is already in use by %q", existing.Name)
			}
		}
		doc.Keys = append(doc.Keys, Key{
			Name:      name,
			Hash:      hash(key),
			Hint:      key[len(key)-4:],
			CreatedAt: time.Now().UTC().Truncate(time.Second),
		})
		return nil
	})
}

// Remove deletes the key with the given name.
func (s *Store) Remove(name string) error {
	return s.update(func(doc *document) error {
		index := slices.IndexFunc(doc.Keys, func(key Key) bool { return key.Name == name })
		if index < 0 {
			return ErrNotFound
		}
		doc.Keys = slices.Delete(doc.Keys, index, index+1)
		return nil
	})
}

// refresh reloads the file when it changed. The caller holds the mutex.
func (s *Store) refresh() error {
	info, err := os.Stat(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		s.byHash, s.modTime, s.size = nil, time.Time{}, 0
		return nil
	}
	if err != nil {
		return err
	}
	if s.byHash != nil && info.ModTime().Equal(s.modTime) && info.Size() == s.size {
		return nil
	}

	doc, err := s.read()
	if err != nil {
		return err
	}
	s.byHash = make(map[string]string, len(doc.Keys))
	for _, key := range doc.Keys {
		s.byHash[key.Hash] = key.Name
	}
	s.modTime, s.size = info.ModTime(), info.Size()
	return nil
}

func (s *Store) read() (document, error) {
	var doc document
	var data []byte
	err := retry(func() (err error) {
		data, err = os.ReadFile(s.path)
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return doc, err
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, fmt.Errorf("%s is not valid: %w", s.path, err)
	}
	for _, key := range doc.Keys {
		if key.Name == "" || !strings.HasPrefix(key.Hash, hashPrefix) {
			return doc, fmt.Errorf("%s has an invalid entry %q; add keys with the \"keys add\" command", s.path, key.Name)
		}
	}
	return doc, nil
}

// update changes the file while holding a lock against other processes, and
// replaces it in one step so that readers never see half a file.
func (s *Store) update(change func(*document) error) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()

	doc, err := s.read()
	if err != nil {
		return err
	}
	if err := change(&doc); err != nil {
		return err
	}
	if doc.Keys == nil {
		doc.Keys = []Key{}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}

	// CreateTemp makes the file readable by its owner only
	temp, err := os.CreateTemp(filepath.Dir(s.path), ".api_keys-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(append(data, '\n'))
	syncErr := temp.Sync()
	if err := errors.Join(writeErr, syncErr, temp.Close()); err != nil {
		return err
	}
	return retry(func() error { return os.Rename(temp.Name(), s.path) })
}

func (s *Store) lock() (func(), error) {
	path := s.path + ".lock"
	for deadline := time.Now().Add(lockTimeout); ; time.Sleep(20 * time.Millisecond) {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			file.Close()
			return func() { os.Remove(path) }, nil
		}
		// Windows reports a lock that is just being deleted as a permission error
		if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("could not lock the key file, delete %s if no other command is running: %w", path, err)
		}
	}
}

// retry covers Windows, where a file cannot be replaced while it is being
// read, nor read while it is being replaced.
func retry(operation func() error) error {
	var err error
	for range 10 {
		if err = operation(); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}

func hash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hashPrefix + hex.EncodeToString(sum[:])
}

func checkName(name string) error {
	if name == "" || strings.TrimSpace(name) != name || len(name) > maxNameLength {
		return fmt.Errorf("the name must have 1 to %d characters and no surrounding whitespace", maxNameLength)
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("the name must not contain control characters")
	}
	return nil
}
