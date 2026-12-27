package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseDomainChallenge(t *testing.T) {
	if name, token, err := ParseDomainChallenge("openai-apps-challenge=abc_DEF-123.x"); err != nil || name != "openai-apps-challenge" || token != "abc_DEF-123.x" {
		t.Fatalf("good setting: %q %q %v", name, token, err)
	}
	for _, bad := range []string{"", "x", "=t", "x=", "Upper=t", "a/b=t", "../x=t", "oauth-protected-resource=t", "x=a b", "x=<script>", "x=a\nb", "x=é"} {
		if _, _, err := ParseDomainChallenge(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestRegisterDomainChallenge(t *testing.T) {
	mux := http.NewServeMux()
	RegisterDomainChallenge(mux, "openai-apps-challenge", "tok123")
	get := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	if w := get("GET", "/.well-known/openai-apps-challenge"); w.Code != 200 || w.Body.String() != "tok123" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("GET: %d %q %q", w.Code, w.Body.String(), w.Header().Get("Content-Type"))
	}
	if w := get("POST", "/.well-known/openai-apps-challenge"); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", w.Code)
	}
	if w := get("GET", "/.well-known/other"); w.Code != http.StatusNotFound {
		t.Fatalf("other name: %d", w.Code)
	}
}
