package apikeys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return Open(filepath.Join(t.TempDir(), "keys.json"))
}

func mustAdd(t *testing.T, s *Store, name string) string {
	t.Helper()
	key, err := s.Add(name, "")
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func expectLookup(t *testing.T, s *Store, key, name string) {
	t.Helper()
	got, ok, err := s.Lookup(key)
	if err != nil {
		t.Fatal(err)
	}
	if got != name || ok != (name != "") {
		t.Errorf("expected %q, got %q (%v)", name, got, ok)
	}
}

func TestAddLookupRemove(t *testing.T) {
	s := newStore(t)
	expectLookup(t, s, "no file yet", "")

	a, b := mustAdd(t, s, "b-client"), mustAdd(t, s, "a-client")
	expectLookup(t, s, a, "b-client")
	expectLookup(t, s, b, "a-client")
	expectLookup(t, s, "unknown", "")
	expectLookup(t, s, "", "")

	keys, err := s.List()
	if err != nil || len(keys) != 2 || keys[0].Name != "a-client" {
		t.Errorf("unexpected list %v, %v", keys, err)
	}

	if err := s.Remove("b-client"); err != nil {
		t.Fatal(err)
	}
	expectLookup(t, s, a, "")
	expectLookup(t, s, b, "a-client")
	if err := s.Remove("b-client"); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestDeletedFileRevokesKeys(t *testing.T) {
	s := newStore(t)
	key := mustAdd(t, s, "client")
	expectLookup(t, s, key, "client")
	if err := os.Remove(s.Path()); err != nil {
		t.Fatal(err)
	}
	expectLookup(t, s, key, "")
}

func TestFileHasNoPlainKeys(t *testing.T) {
	s := newStore(t)
	key := mustAdd(t, s, "client")
	data, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), key) {
		t.Error("the file contains the plain key")
	}
}

func TestAddRejects(t *testing.T) {
	s := newStore(t)
	key := mustAdd(t, s, "client")
	for name, input := range map[string][2]string{
		"duplicate name":  {"client", ""},
		"duplicate key":   {"other", key},
		"empty name":      {"", ""},
		"padded name":     {" x", ""},
		"control in name": {"a\nb", ""},
		"short key":       {"short", "abc"},
	} {
		if _, err := s.Add(input[0], input[1]); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestInvalidFileIsAnError(t *testing.T) {
	for _, content := range []string{"{", `{"keys":[{"name":"x","key":"plain"}]}`} {
		s := newStore(t)
		if err := os.WriteFile(s.Path(), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Lookup("plain"); err == nil {
			t.Errorf("%s: expected an error", content)
		}
	}
}

// Separate stores stand in for separate processes.
func TestConcurrentWritersAndReaders(t *testing.T) {
	server := newStore(t)
	first := mustAdd(t, server, "first")
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := Open(server.Path()).Add(fmt.Sprint("client", i), ""); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			for range 20 {
				if _, ok, err := server.Lookup(first); !ok || err != nil {
					t.Errorf("lookup failed during writes: %v, %v", ok, err)
				}
			}
		}()
	}
	wg.Wait()
	if keys, err := server.List(); len(keys) != 11 || err != nil {
		t.Errorf("expected 11 keys, got %d, %v", len(keys), err)
	}
}
