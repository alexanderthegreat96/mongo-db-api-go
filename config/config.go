// Package config locates and loads the application settings.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/alexanderthegreat96/envparser/v3"
)

// Config holds every setting of the application. It is read-only once loaded.
type Config struct {
	source string
	isDev  bool

	apiHost            string
	apiPort            string
	apiKey             string
	apiKeysFile        string
	trustedProxies     string
	rateLimitPerMinute int
	rateLimitBurst     int
	waitForMongo       bool
	waitSeconds        int
	mongoHost          string
	mongoPort          string
	mongoDatabase      string
	mongoTable         string
	mongoUsername      string
	mongoPassword      string
	useTimestamps      bool
	debug              bool
}

// Source describes where the settings were loaded from.
func (c *Config) Source() string { return c.source }

// IsDev tells whether the app runs in development mode, which disables
// authentication.
func (c *Config) IsDev() bool { return c.isDev }

// APIHost is the address the API listens on.
func (c *Config) APIHost() string { return c.apiHost }

// APIPort is the port the API listens on.
func (c *Config) APIPort() string { return c.apiPort }

// APIKey is the key clients must send. Empty disables authentication.
func (c *Config) APIKey() string { return c.apiKey }

// APIKeysFile is the path of the JSON file with the named API keys. It is
// always data/api_keys.json in the directory of the .env.
func (c *Config) APIKeysFile() string { return c.apiKeysFile }

// RateLimitPerMinute is the sustained number of requests a client may send per
// minute. 0 disables rate limiting.
func (c *Config) RateLimitPerMinute() int { return c.rateLimitPerMinute }

// RateLimitBurst is the number of requests a client may send at once.
func (c *Config) RateLimitBurst() int { return c.rateLimitBurst }

// TrustedProxies lists the addresses or CIDR ranges of reverse proxies whose
// forwarding headers are used to determine the address of a client.
func (c *Config) TrustedProxies() []string {
	var proxies []string
	for _, proxy := range strings.Split(c.trustedProxies, ",") {
		if proxy = strings.TrimSpace(proxy); proxy != "" {
			proxies = append(proxies, proxy)
		}
	}
	return proxies
}

// WaitForMongo tells whether to pause before the first connection attempt.
func (c *Config) WaitForMongo() bool { return c.waitForMongo }

// WaitSeconds is the length of that pause.
func (c *Config) WaitSeconds() int { return c.waitSeconds }

// MongoHost is the address of the MongoDB server.
func (c *Config) MongoHost() string { return c.mongoHost }

// MongoPort is the port of the MongoDB server.
func (c *Config) MongoPort() string { return c.mongoPort }

// MongoDatabase is the default database.
func (c *Config) MongoDatabase() string { return c.mongoDatabase }

// MongoTable is the default collection.
func (c *Config) MongoTable() string { return c.mongoTable }

// MongoUsername is the MongoDB login.
func (c *Config) MongoUsername() string { return c.mongoUsername }

// MongoPassword is the MongoDB password. Do not log it.
func (c *Config) MongoPassword() string { return c.mongoPassword }

// UseTimestamps tells whether created_at and updated_at are maintained.
func (c *Config) UseTimestamps() bool { return c.useTimestamps }

// Debug tells whether debug logging is enabled.
func (c *Config) Debug() bool { return c.debug }

// settings that may be supplied as environment variables
var keys = []string{
	"IS_DEV", "API_HOST", "API_PORT", "API_KEY",
	"RATE_LIMIT_PER_MINUTE", "RATE_LIMIT_BURST", "TRUSTED_PROXIES",
	"WAIT_FOR_MONGO_ON_BOOT", "WAIT_AT_BOOT",
	"HANDLER_USE_TIMESTAMPS", "HANDLER_DEBUG",
	"MONGO_DB_HOST", "MONGO_DB_PORT", "MONGO_DB_NAME", "MONGO_DB_TABLE",
	"MONGO_DB_USERNAME", "MONGO_DB_PASSWORD",
}

// Load reads the first .env found in the project root, the working directory
// or the directory of the executable. Environment variables supply anything
// the file does not set. A value of the wrong type is an error.
func Load() (*Config, error) {
	executableDir := ""
	if path, err := os.Executable(); err == nil {
		executableDir = filepath.Dir(path)
	}
	return load(executableDir)
}

func load(executableDir string) (*Config, error) {
	file, err := loadEnv(executableDir)
	if err != nil {
		return nil, err
	}
	cfg, err := newConfig(file.env, file.source)
	if err != nil {
		return nil, err
	}
	// Relative to the .env, not to the working directory: the server and the
	// key commands must use the same file wherever they are started.
	cfg.apiKeysFile = filepath.Join(file.dir, cfg.apiKeysFile)
	return cfg, nil
}

// New builds a configuration from the given values, using the names of the
// .env settings. Anything left out gets its default.
func New(values map[string]any) (*Config, error) {
	return newConfig(&envparser.EnvData{EnvContents: values}, "given values")
}

func newConfig(env *envparser.EnvData, source string) (*Config, error) {
	r := reader{env: env}
	cfg := &Config{
		source:      source,
		apiKeysFile: filepath.Join("data", "api_keys.json"),

		isDev:              read(&r, "IS_DEV", "bool", false),
		apiHost:            read(&r, "API_HOST", "string", "0.0.0.0"),
		apiPort:            read(&r, "API_PORT", "string", "9776"),
		apiKey:             read(&r, "API_KEY", "string", ""),
		trustedProxies:     read(&r, "TRUSTED_PROXIES", "string", ""),
		rateLimitPerMinute: read(&r, "RATE_LIMIT_PER_MINUTE", "int", 600),
		rateLimitBurst:     read(&r, "RATE_LIMIT_BURST", "int", 100),
		waitForMongo:       read(&r, "WAIT_FOR_MONGO_ON_BOOT", "bool", false),
		waitSeconds:        read(&r, "WAIT_AT_BOOT", "int", 30),
		mongoHost:          read(&r, "MONGO_DB_HOST", "string", "localhost"),
		mongoPort:          read(&r, "MONGO_DB_PORT", "string", "27017"),
		mongoDatabase:      read(&r, "MONGO_DB_NAME", "string", "test"),
		mongoTable:         read(&r, "MONGO_DB_TABLE", "string", "test"),
		mongoUsername:      read(&r, "MONGO_DB_USERNAME", "string", "admin"),
		mongoPassword:      read(&r, "MONGO_DB_PASSWORD", "string", "admin"),
		useTimestamps:      read(&r, "HANDLER_USE_TIMESTAMPS", "bool", true),
		debug:              read(&r, "HANDLER_DEBUG", "bool", false),
	}
	if cfg.rateLimitPerMinute < 0 {
		r.errs = append(r.errs, errors.New("RATE_LIMIT_PER_MINUTE must not be negative"))
	}
	if cfg.rateLimitPerMinute > 0 && cfg.rateLimitBurst < 1 {
		r.errs = append(r.errs, errors.New("RATE_LIMIT_BURST must be at least 1"))
	}
	if err := errors.Join(r.errs...); err != nil {
		return nil, err
	}
	return cfg, nil
}

// reader collects every invalid setting so they can be reported together.
type reader struct {
	env  *envparser.EnvData
	errs []error
}

func read[T string | bool | int](r *reader, key, kind string, defaultValue T) T {
	raw, err := r.env.GetValue(key, kind, defaultValue)
	value, ok := raw.(T)
	if err != nil || !ok {
		// the value is left out of the message, it could be a misplaced secret
		r.errs = append(r.errs, fmt.Errorf("%s must be a valid %s (comments need their own line)", key, kind))
		return defaultValue
	}
	return value
}

type envFile struct {
	env    *envparser.EnvData
	source string
	dir    string
}

func loadEnv(executableDir string) (*envFile, error) {
	workingDir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	file, err := findEnvFile(workingDir, executableDir)
	if err != nil {
		return nil, err
	}

	if file == nil {
		// Without this check a misplaced .env would start the API on default
		// credentials and without its API key.
		if os.Getenv("MONGO_DB_HOST") == "" {
			return nil, errors.New("no .env file found and MONGO_DB_HOST is not set in the environment")
		}
		file = &envFile{env: &envparser.EnvData{}, source: "environment variables", dir: workingDir}
	}

	if file.env.EnvContents == nil {
		file.env.EnvContents = make(map[string]any)
	}
	for _, key := range keys {
		if _, exists := file.env.EnvContents[key]; exists {
			continue
		}
		if value := os.Getenv(key); value != "" {
			file.env.EnvContents[key] = value
		}
	}
	return file, nil
}

// findEnvFile returns nil when there is no .env in any location.
func findEnvFile(workingDir, executableDir string) (*envFile, error) {
	for _, dir := range []string{projectRoot(workingDir), workingDir, executableDir} {
		if dir == "" {
			continue
		}
		path := filepath.Join(dir, ".env")
		env, err := envparser.New(envparser.WithFilename(path), envparser.WithRootPath(false))
		if err == nil {
			return &envFile{env: env, source: path, dir: dir}, nil
		}
		// a file that exists but cannot be read must not be skipped
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return nil, nil
}

// projectRoot returns the closest directory that looks like a project, or "".
func projectRoot(dir string) string {
	for {
		for _, marker := range []string{"go.mod", ".git", ".project-root", ".root"} {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
