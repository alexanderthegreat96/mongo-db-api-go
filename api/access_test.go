package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexanderthegreat96/mongo-db-api-go/apikeys"
	"github.com/gin-gonic/gin"
)

// apiKeyMiddleware is the access check with only a master key and no limit.
// An empty key stands for development mode.
func apiKeyMiddleware(masterKey string) gin.HandlerFunc {
	return accessMiddleware(masterKey != "", masterKey, apikeys.Open(""), newRateLimiter(0, 0))
}

func accessRouter(t *testing.T, requireKey bool, masterKey string, store *apikeys.Store, limiter *rateLimiter) func(key, address string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	router.Use(accessMiddleware(requireKey, masterKey, store, limiter))
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })
	return func(key, address string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = address + ":1"
		req.Header.Set("X-Forwarded-For", "9.9.9.9")
		if key != "" {
			req.Header.Set("X-Api-Key", key)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
}

func expectCode(t *testing.T, what string, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Errorf("%s: expected %d, got %d: %s", what, code, w.Code, w.Body)
	}
}

func TestStoredKeysTakeEffectWhileRunning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	get := accessRouter(t, true, "", apikeys.Open(path), newRateLimiter(0, 0))
	cli := apikeys.Open(path) // a different process in practice

	expectCode(t, "no keys configured", get("", "1.1.1.1"), 401)
	key, err := cli.Add("client", "")
	if err != nil {
		t.Fatal(err)
	}
	expectCode(t, "missing key", get("", "1.1.1.1"), 401)
	expectCode(t, "wrong key", get("wrong", "1.1.1.1"), 401)
	expectCode(t, "valid key", get(key, "1.1.1.1"), 200)

	if err := cli.Remove("client"); err != nil {
		t.Fatal(err)
	}
	expectCode(t, "removed key", get(key, "1.1.1.1"), 401)
	expectCode(t, "last key removed", get("", "1.1.1.1"), 401)

	if err := os.WriteFile(path, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	expectCode(t, "broken file", get(key, "1.1.1.1"), 500)
}

func TestMasterKeyWorksNextToStoredKeys(t *testing.T) {
	store := apikeys.Open(filepath.Join(t.TempDir(), "keys.json"))
	key, err := store.Add("client", "")
	if err != nil {
		t.Fatal(err)
	}
	get := accessRouter(t, true, "master", store, newRateLimiter(60, 1))
	expectCode(t, "master", get("master", "1.1.1.1"), 200)
	expectCode(t, "stored key has its own limit", get(key, "1.1.1.1"), 200)
	expectCode(t, "master over limit", get("master", "2.2.2.2"), 429)
}

func TestLimitPerAddress(t *testing.T) {
	get := accessRouter(t, false, "", apikeys.Open(""), newRateLimiter(60, 2))
	expectCode(t, "first", get("", "1.1.1.1"), 200)
	expectCode(t, "second", get("", "1.1.1.1"), 200)
	limited := get("", "1.1.1.1")
	expectCode(t, "third", limited, 429)
	if limited.Header().Get("Retry-After") != "1" {
		t.Errorf("unexpected Retry-After %q", limited.Header().Get("Retry-After"))
	}
	expectCode(t, "other address", get("", "2.2.2.2"), 200)
}

func TestFailedKeysAreLimitedPerAddress(t *testing.T) {
	get := accessRouter(t, true, "master", apikeys.Open(""), newRateLimiter(60, 2))
	expectCode(t, "guess 1", get("a", "1.1.1.1"), 401)
	expectCode(t, "guess 2", get("b", "1.1.1.1"), 401)
	expectCode(t, "guess 3", get("c", "1.1.1.1"), 429)
	expectCode(t, "a valid key is not affected", get("master", "1.1.1.1"), 200)
}

func TestLimiterRefillsAndForgets(t *testing.T) {
	limiter := newRateLimiter(60, 1)
	now := time.Now()
	if ok, _ := limiter.allow("a", now); !ok {
		t.Error("first request must pass")
	}
	for range 5 { // refused requests must not push the wait further out
		if ok, wait := limiter.allow("a", now); ok || wait > time.Second {
			t.Errorf("expected a wait of up to a second, got %v %v", ok, wait)
		}
	}
	if ok, _ := limiter.allow("a", now.Add(time.Second)); !ok {
		t.Error("must be allowed after the refill")
	}
	limiter.allow("b", now.Add(2*time.Minute))
	if _, kept := limiter.clients["a"]; kept || len(limiter.clients) != 1 {
		t.Error("idle clients must be forgotten")
	}
}
