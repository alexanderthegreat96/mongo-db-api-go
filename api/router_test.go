package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alexanderthegreat96/mongo-db-api-go/apikeys"
	"github.com/alexanderthegreat96/mongo-db-api-go/config"
	"github.com/alexanderthegreat96/mongo-db-api-go/driver"
	"github.com/gin-gonic/gin"
)

// These run against the real routes. Every request here must be refused before
// a database connection is attempted, so no MongoDB is needed.
func TestRouterRejectsUnsafeFilters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg, err := config.New(map[string]any{"IS_DEV": "true", "RATE_LIMIT_PER_MINUTE": "0"})
	if err != nil {
		t.Fatal(err)
	}
	router, err := NewRouter(&driver.MongoDBHandler{}, cfg, apikeys.Open(""))
	if err != nil {
		t.Fatal(err)
	}

	filters := map[string]string{
		"unknown operator":     "query_and=" + url.QueryEscape("status,bogus,x"),
		"missing value":        "query_and=" + url.QueryEscape("status,="),
		"one bad among good":   "query_and=" + url.QueryEscape("a,=,1|b,bogus,2"),
		"bad or condition":     "query_and=" + url.QueryEscape("a,=,1") + "&query_or=" + url.QueryEscape("b,bogus,2"),
		"empty list":           "query_and=" + url.QueryEscape("status,in,[]"),
		"operator as field":    "query_and=" + url.QueryEscape("$or,=,1") + "&query_or=" + url.QueryEscape("a,=,1"),
		"bad encoding":         "query_and=" + url.QueryEscape("a,=,1") + "&query_or=b,like,50%",
		"repeated parameter":   "query_and=" + url.QueryEscape("a,=,1") + "&query_and=" + url.QueryEscape("b,=,2"),
		"invalid auto_convert": "auto_convert_inputs=maybe&query_and=" + url.QueryEscape("a,=,1"),
		"invalid ObjectId":     "query_and=" + url.QueryEscape("ref,!=,ObjectId(nope)"),
	}
	routes := []struct{ method, path string }{
		{http.MethodGet, "/db/d/t/select"},
		{http.MethodGet, "/db/d/t/count"},
		{http.MethodPut, "/db/d/t/update-where"},
		{http.MethodDelete, "/db/d/t/delete-where"},
	}

	check := func(t *testing.T, method, target string) {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader("payload="+url.QueryEscape(`{"x":1}`)))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: expected 400, got %d: %s", method, target, w.Code, w.Body)
		}
	}

	for name, query := range filters {
		t.Run(name, func(t *testing.T) {
			for _, route := range routes {
				check(t, route.method, route.path+"?"+query)
			}
		})
	}

	t.Run("writes without any filter", func(t *testing.T) {
		for _, query := range []string{"", "?query_and=", "?query_and=[]", "?query_nad=a,=,1"} {
			check(t, http.MethodPut, "/db/d/t/update-where"+query)
			check(t, http.MethodDelete, "/db/d/t/delete-where"+query)
		}
	})
}

func TestRouterReportsInsertFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// an unusable port makes the connection fail immediately
	cfg, err := config.New(map[string]any{"IS_DEV": "true", "MONGO_DB_HOST": "127.0.0.1", "MONGO_DB_PORT": "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	router, err := NewRouter(driver.MongoDB(cfg), cfg, apikeys.Open(""))
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/db/d/t/insert", strings.NewReader("payload="+url.QueryEscape(`{"x":1}`)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("expected 500, got %d: %s", w.Code, w.Body)
	}
}

func TestRouterRequiresKeyOutsideDevelopment(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// an invalid filter shows with a 400 that the request got past the key check
	const target = "/db/d/t/select?query_and=invalid"
	for isDev, expected := range map[string]int{
		"true":  http.StatusBadRequest,
		"false": http.StatusUnauthorized,
	} {
		cfg, err := config.New(map[string]any{"IS_DEV": isDev})
		if err != nil {
			t.Fatal(err)
		}
		router, err := NewRouter(&driver.MongoDBHandler{}, cfg, apikeys.Open(""))
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != expected {
			t.Errorf("IS_DEV=%s: expected %d, got %d", isDev, expected, w.Code)
		}
	}
}
