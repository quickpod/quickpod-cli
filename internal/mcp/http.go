package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// HTTPOptions configures the HTTP form of the server.
type HTTPOptions struct {
	// NewServer builds the server for one request from the caller's
	// credential. The credential lives for that request only: it is not
	// stored and not logged.
	NewServer func(credential string) *Server
	// ValidCredential says whether a credential has the right shape, before
	// anything is done with it.
	ValidCredential func(credential string) bool
	// AllowedOrigins: the Origin values a browser may call from. A request
	// that names any other Origin is refused (no browser page should reach
	// this server; this stops DNS-rebinding and cross-site calls).
	AllowedOrigins []string
	// RequestsPerMinute per credential and per client address; 0: 120.
	RequestsPerMinute int
	// ClientAddress returns the caller's address for rate limiting.
	ClientAddress func(r *http.Request) string
	// Logf gets one line per refused request; never a credential.
	Logf func(format string, args ...any)
	// ResourceMetadataURL, when set, is named in the 401 answer, so an MCP
	// client can find out how a person signs in (see OAuth).
	ResourceMetadataURL string
}

// HTTPHandler serves MCP over HTTP on one path: POST a JSON-RPC message, get
// the answer as application/json. There are no sessions and no streams, so
// GET and DELETE answer 405.
func HTTPHandler(opts HTTPOptions) http.Handler {
	limit := opts.RequestsPerMinute
	if limit <= 0 {
		limit = 120
	}
	byKey := newRateLimiter(limit)
	byAddress := newRateLimiter(limit * 2)
	// Callers without a credential get a small allowance of their own, so a
	// flood of them cannot be used to guess keys or load the server.
	unauthenticated := newRateLimiter(30)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	address := func(r *http.Request) string {
		if opts.ClientAddress != nil {
			return opts.ClientAddress(r)
		}
		return r.RemoteAddr
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if origin := r.Header.Get("Origin"); origin != "" {
			allowed := false
			for _, candidate := range opts.AllowedOrigins {
				allowed = allowed || candidate == origin
			}
			if !allowed {
				logf("refused: origin not allowed, from %s", address(r))
				httpError(w, http.StatusForbidden, "origin not allowed")
				return
			}
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			httpError(w, http.StatusMethodNotAllowed, "POST a JSON-RPC message to this address")
			return
		}
		from := address(r)
		credential := bearerCredential(r)
		if credential == "" || (opts.ValidCredential != nil && !opts.ValidCredential(credential)) {
			if !unauthenticated.allow(from) {
				httpError(w, http.StatusTooManyRequests, "too many requests")
				return
			}
			challenge := `Bearer realm="quickpod-mcp"`
			if opts.ResourceMetadataURL != "" {
				challenge += `, resource_metadata="` + opts.ResourceMetadataURL + `"`
			}
			w.Header().Set("WWW-Authenticate", challenge)
			httpError(w, http.StatusUnauthorized, "send a QuickPod agent key: Authorization: Bearer qpk_...")
			return
		}
		if !byKey.allow(credentialFingerprint(credential)) || !byAddress.allow(from) {
			logf("refused: rate limit, from %s", from)
			w.Header().Set("Retry-After", "60")
			httpError(w, http.StatusTooManyRequests, "too many requests: slow down")
			return
		}
		if contentType := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(contentType), "application/json") {
			httpError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxMessageBytes))
		if err != nil {
			httpError(w, http.StatusRequestEntityTooLarge, "message too large")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		answer := opts.NewServer(credential).HandleMessage(ctx, body)
		if answer == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	})
}

func httpError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"` + message + `"}}`))
}

// bearerCredential reads the caller's key from the Authorization header
// ("Bearer <key>") or from X-API-Key. Never from the URL.
func bearerCredential(r *http.Request) string {
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authorization) > 7 && strings.EqualFold(authorization[:7], "bearer ") {
		return strings.TrimSpace(authorization[7:])
	}
	return strings.TrimSpace(r.Header.Get("X-API-Key"))
}

// credentialFingerprint names a credential in the rate limiter without
// keeping the credential itself in memory.
func credentialFingerprint(credential string) string {
	sum := sha256.Sum256([]byte(credential))
	return hex.EncodeToString(sum[:8])
}

// rateLimiter: a fixed window of one minute per name.
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window int64
	counts map[string]int
}

func newRateLimiter(limit int) *rateLimiter {
	return &rateLimiter{limit: limit, counts: map[string]int{}}
}

func (l *rateLimiter) allow(name string) bool {
	return l.allowAt(name, time.Now())
}

func (l *rateLimiter) allowAt(name string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if window := now.Unix() / 60; window != l.window {
		l.window = window
		l.counts = map[string]int{}
	}
	// A flood of different names must not grow the table without bound.
	if len(l.counts) >= 50000 {
		if _, known := l.counts[name]; !known {
			return false
		}
	}
	l.counts[name]++
	return l.counts[name] <= l.limit
}
