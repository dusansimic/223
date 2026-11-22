package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHandler(t *testing.T) {
	h := Handler(fstest.MapFS{
		"index.html":    {Data: []byte("<html>spa</html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
		"favicon.svg":   {Data: []byte("<svg/>")},
	})
	tests := []struct {
		name, method, path string
		code               int
		body, cache        string
	}{
		{"root", "GET", "/", 200, "spa", "no-cache"},
		{"index explicit", "GET", "/index.html", 200, "spa", "no-cache"},
		{"deep link", "GET", "/messages/1", 200, "spa", "no-cache"},
		{"asset immutable", "GET", "/assets/app.js", 200, "console.log", "public, max-age=31536000, immutable"},
		{"missing asset", "GET", "/assets/nope.js", 404, "", ""},
		{"static file", "GET", "/favicon.svg", 200, "<svg/>", ""},
		{"api not intercepted", "GET", "/wasched.v1.AuthService/Login", 404, "", ""},
		{"healthz not intercepted", "GET", "/healthz", 404, "", ""},
		{"traversal", "GET", "/../index.html", 200, "spa", "no-cache"},
		{"head", "HEAD", "/messages", 200, "", "no-cache"},
		{"post", "POST", "/", 405, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := get(t, h, tc.method, tc.path)
			if rec.Code != tc.code {
				t.Fatalf("code = %d, want %d", rec.Code, tc.code)
			}
			if !strings.Contains(rec.Body.String(), tc.body) {
				t.Errorf("body = %q, want contains %q", rec.Body.String(), tc.body)
			}
			if tc.method == "HEAD" && rec.Body.Len() != 0 {
				t.Error("HEAD returned a body")
			}
			if tc.cache != "" && rec.Header().Get("Cache-Control") != tc.cache {
				t.Errorf("Cache-Control = %q, want %q", rec.Header().Get("Cache-Control"), tc.cache)
			}
		})
	}
}

func TestMissingIndex(t *testing.T) {
	if rec := get(t, Handler(fstest.MapFS{}), "GET", "/x"); rec.Code != 404 {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestEmbeddedPlaceholder(t *testing.T) {
	if rec := get(t, Handler(Dist()), "GET", "/"); rec.Code != 200 {
		t.Fatalf("embedded index code = %d", rec.Code)
	}
}
