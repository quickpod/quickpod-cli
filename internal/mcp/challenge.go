package mcp

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// A directory that lists this endpoint may ask its operator to prove the
// host is theirs by serving a token it hands out, as plain text, under
// /.well-known/. The token is public by nature (anyone can fetch it) and
// proves nothing but control of the host.

var (
	challengeName  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	challengeToken = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,256}$`)
)

// ParseDomainChallenge reads one "name=token" setting: the token is served
// at /.well-known/<name>. Names of the sign-in documents cannot be taken.
func ParseDomainChallenge(setting string) (name, token string, err error) {
	name, token, ok := strings.Cut(setting, "=")
	if !ok || !challengeName.MatchString(name) || strings.HasPrefix(name, "oauth-") {
		return "", "", fmt.Errorf("domain challenge %q: want name=token, the name in lower-case letters, digits and dashes", setting)
	}
	if !challengeToken.MatchString(token) {
		return "", "", fmt.Errorf("domain challenge %q: the token is 1 to 256 letters, digits or . _ ~ + / = -", name)
	}
	return name, token, nil
}

// RegisterDomainChallenge serves the token, and nothing but the token, at
// /.well-known/<name>.
func RegisterDomainChallenge(mux *http.ServeMux, name, token string) {
	mux.HandleFunc("/.well-known/"+name, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(token))
		}
	})
}
