package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexanderthegreat96/mongo-db-api-go/apikeys"
	"github.com/alexanderthegreat96/mongo-db-api-go/config"
)

func TestCommands(t *testing.T) {
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	path := filepath.Join(dir, "data", "api_keys.json")
	served := 0
	run := func(args ...string) (string, error) {
		root := NewRootCommand(
			func() (*config.Config, error) { return config.New(nil) },
			func(*config.Config) error { served++; return nil },
		)
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(args)
		err := root.Execute()
		return out.String(), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out
	}

	key := strings.TrimSpace(must("keys", "add", "billing"))
	if name, ok, _ := apikeys.Open(path).Lookup(key); !ok || name != "billing" {
		t.Errorf("the printed key %q does not work", key)
	}
	must("keys", "add", "legacy", "--key", "my-existing-key-1234")
	list := must("keys", "list")
	if !strings.Contains(list, "billing") || !strings.Contains(list, "...1234") || strings.Contains(list, key) {
		t.Errorf("unexpected list:\n%s", list)
	}
	must("keys", "remove", "billing")
	if strings.Contains(must("keys", "list"), "billing") {
		t.Error("billing was not removed")
	}

	for _, args := range [][]string{
		{"keys", "add"}, {"keys", "add", "legacy"}, {"keys", "add", "x", "--key", ""},
		{"keys", "remove", "missing"}, {"bogus"},
	} {
		if _, err := run(args...); err == nil {
			t.Errorf("%v: expected an error", args)
		}
	}

	if served != 0 {
		t.Error("key commands must not start the server")
	}
	must()
	must("serve")
	if served != 2 {
		t.Errorf("expected the server to start twice, got %d", served)
	}
}
