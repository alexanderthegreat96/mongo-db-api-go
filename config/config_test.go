package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) (workDir, executableDir string) {
	t.Helper()
	for _, key := range keys {
		t.Setenv(key, "")
	}
	workDir, executableDir = t.TempDir(), t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	return workDir, executableDir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func expectHost(t *testing.T, executableDir, expected string) {
	t.Helper()
	cfg, err := load(executableDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MongoHost() != expected {
		t.Errorf("expected host %q, got %q from %s", expected, cfg.MongoHost(), cfg.Source())
	}
}

func TestLoadFromProjectRoot(t *testing.T) {
	workDir, executableDir := setup(t)
	write(t, workDir, ".root", "")
	write(t, workDir, ".env", "MONGO_DB_HOST=root")
	write(t, executableDir, ".env", "MONGO_DB_HOST=executable")
	sub := filepath.Join(workDir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(sub); err != nil {
		t.Fatal(err)
	}
	expectHost(t, executableDir, "root")
}

func TestLoadWithoutProjectRoot(t *testing.T) {
	workDir, executableDir := setup(t)
	write(t, executableDir, ".env", "MONGO_DB_HOST=executable")
	expectHost(t, executableDir, "executable")

	write(t, workDir, ".env", "MONGO_DB_HOST=working")
	expectHost(t, executableDir, "working")
}

func TestLoadFromEnvironment(t *testing.T) {
	_, executableDir := setup(t)
	t.Setenv("MONGO_DB_HOST", "environment")
	expectHost(t, executableDir, "environment")
}

func TestFileWinsAndEnvironmentFillsGaps(t *testing.T) {
	workDir, executableDir := setup(t)
	write(t, workDir, ".env", "MONGO_DB_HOST=file")
	t.Setenv("MONGO_DB_HOST", "environment")
	t.Setenv("API_KEY", "secret")
	expectHost(t, executableDir, "file")

	cfg, err := load(executableDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIKey() != "secret" {
		t.Errorf("expected API_KEY from the environment, got %q", cfg.APIKey())
	}
}

func TestLoadRefusesMissingSettings(t *testing.T) {
	_, executableDir := setup(t)
	if _, err := load(executableDir); err == nil {
		t.Error("expected an error without a .env file or environment")
	}
}

func TestGetters(t *testing.T) {
	check := func(t *testing.T, values map[string]any, expected []any) {
		t.Helper()
		c, err := New(values)
		if err != nil {
			t.Fatal(err)
		}
		actual := []any{
			c.APIHost(), c.APIPort(), c.APIKey(), c.WaitForMongo(), c.WaitSeconds(),
			c.MongoHost(), c.MongoPort(), c.MongoDatabase(), c.MongoTable(),
			c.MongoUsername(), c.MongoPassword(), c.UseTimestamps(), c.Debug(),
			c.APIKeysFile(), c.RateLimitPerMinute(), c.RateLimitBurst(), strings.Join(c.TrustedProxies(), "+"),
		}
		for i := range expected {
			if actual[i] != expected[i] {
				t.Errorf("getter %d: expected %v, got %v", i, expected[i], actual[i])
			}
		}
	}

	t.Run("defaults", func(t *testing.T) {
		check(t, nil, []any{"0.0.0.0", "9776", "", false, 30,
			"localhost", "27017", "test", "test", "admin", "admin", true, false, filepath.Join("data", "api_keys.json"), 600, 100, ""})
	})
	t.Run("values", func(t *testing.T) {
		check(t, map[string]any{
			"API_HOST": "h", "API_PORT": "1", "API_KEY": "k",
			"WAIT_FOR_MONGO_ON_BOOT": "true", "WAIT_AT_BOOT": "5",
			"MONGO_DB_HOST": "mh", "MONGO_DB_PORT": "2", "MONGO_DB_NAME": "db", "MONGO_DB_TABLE": "tb",
			"MONGO_DB_USERNAME": "u", "MONGO_DB_PASSWORD": "p",
			"HANDLER_USE_TIMESTAMPS": "false", "HANDLER_DEBUG": "true",
			"RATE_LIMIT_PER_MINUTE": "7", "RATE_LIMIT_BURST": "3", "TRUSTED_PROXIES": "10.0.0.1, 10.1.0.0/16",
		}, []any{"h", "1", "k", true, 5, "mh", "2", "db", "tb", "u", "p", false, true, filepath.Join("data", "api_keys.json"), 7, 3, "10.0.0.1+10.1.0.0/16"})
	})
}

func TestLoadReportsEveryInvalidValue(t *testing.T) {
	workDir, executableDir := setup(t)
	write(t, workDir, ".env", "HANDLER_USE_TIMESTAMPS=true   # comment\nWAIT_AT_BOOT=soon")
	_, err := load(executableDir)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, key := range []string{"HANDLER_USE_TIMESTAMPS", "WAIT_AT_BOOT"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("expected %s in %q", key, err)
		}
	}
}

func TestKeysFileIsRelativeToEnvFile(t *testing.T) {
	workDir, executableDir := setup(t)
	write(t, executableDir, ".env", "")
	cfg, err := load(executableDir)
	if err != nil {
		t.Fatal(err)
	}
	if expected := filepath.Join(executableDir, "data", "api_keys.json"); cfg.APIKeysFile() != expected {
		t.Errorf("expected %s, got %s (working directory %s)", expected, cfg.APIKeysFile(), workDir)
	}
}

func TestInvalidRateLimits(t *testing.T) {
	for _, values := range []map[string]any{
		{"RATE_LIMIT_PER_MINUTE": "-1"},
		{"RATE_LIMIT_BURST": "0"},
	} {
		if _, err := New(values); err == nil {
			t.Errorf("%v: expected an error", values)
		}
	}
	if _, err := New(map[string]any{"RATE_LIMIT_PER_MINUTE": "0", "RATE_LIMIT_BURST": "0"}); err != nil {
		t.Errorf("0 must disable the limit: %v", err)
	}
}

func TestIsDev(t *testing.T) {
	for value, expected := range map[string]bool{"true": true, "false": false} {
		cfg, err := New(map[string]any{"IS_DEV": value})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.IsDev() != expected {
			t.Errorf("%s: expected %v", value, expected)
		}
	}
	if cfg, _ := New(nil); cfg.IsDev() {
		t.Error("development mode must be opt-in")
	}
	if _, err := New(map[string]any{"IS_DEV": "ture"}); err == nil {
		t.Error("expected an error for an invalid value")
	}
}
