package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quickpod-cli/internal/app"
)

const testAPIKey = "qpk_0123456789abcdef.c2VjcmV0LXZhbHVl"

// setupLoginTest points the CLI at a fake API and a temporary config file.
func setupLoginTest(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	oldConfigPath, oldConfig, oldClient, oldOverride := configPath, runtimeConfig, apiClient, apiKeyOverride
	t.Cleanup(func() {
		configPath, runtimeConfig, apiClient, apiKeyOverride = oldConfigPath, oldConfig, oldClient, oldOverride
	})

	configPath = filepath.Join(t.TempDir(), "quickpod-cli", "config.json")
	runtimeConfig = app.DefaultConfig()
	runtimeConfig.BaseURL = server.URL
	apiClient = app.NewClient(server.URL, "")
	return configPath
}

func readStoredConfig(t *testing.T, path string) app.Config {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config not written: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config permissions = %o, want 600", perm)
	}
	config, err := app.LoadConfig(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return config
}

func TestLoginWithAPIKeySendsXAPIKeyAndStoresKey(t *testing.T) {
	var gotKey, gotAuth string
	path := setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/update/auth/me" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		gotKey = r.Header.Get("X-API-Key")
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 42, "email": "user@example.com"})
	})

	result, err := loginWithAPIKey(context.Background(), "  "+testAPIKey+"\n")
	if err != nil {
		t.Fatalf("loginWithAPIKey: %v", err)
	}
	if gotKey != testAPIKey {
		t.Fatalf("X-API-Key = %q, want %q", gotKey, testAPIKey)
	}
	if strings.HasPrefix(gotAuth, "Bearer ") {
		t.Fatalf("API key must not be sent as a bearer token: %q", gotAuth)
	}
	if result.ScopeLimited || app.StringValue(result.Profile["email"]) != "user@example.com" {
		t.Fatalf("unexpected result %+v", result)
	}
	if stored := readStoredConfig(t, path); stored.Token != testAPIKey {
		t.Fatalf("stored token = %q, want the API key", stored.Token)
	}
	if apiClient.Token != testAPIKey {
		t.Fatalf("client token not updated")
	}
}

func TestLoginWithAPIKeyRejectedKeyIsNotSaved(t *testing.T) {
	path := setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Unauthorized"}`))
	})

	_, err := loginWithAPIKey(context.Background(), testAPIKey)
	if err == nil || !strings.Contains(err.Error(), "rejected") || !strings.Contains(err.Error(), consoleAPIKeysURL) {
		t.Fatalf("expected a rejection pointing at the console, got %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("config must not be written for a rejected key")
	}
}

func TestLoginWithAPIKeyWithoutProfileScopeIsAccepted(t *testing.T) {
	path := setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"API key does not have the required scope"}`))
	})

	result, err := loginWithAPIKey(context.Background(), testAPIKey)
	if err != nil {
		t.Fatalf("loginWithAPIKey: %v", err)
	}
	if !result.ScopeLimited {
		t.Fatalf("expected ScopeLimited")
	}
	if stored := readStoredConfig(t, path); stored.Token != testAPIKey {
		t.Fatalf("stored token = %q", stored.Token)
	}
}

func TestLoginWithAPIKeyOtherForbiddenIsAnError(t *testing.T) {
	path := setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"Account suspended"}`))
	})

	if _, err := loginWithAPIKey(context.Background(), testAPIKey); err == nil {
		t.Fatalf("expected an error")
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("config must not be written")
	}
}

func TestLoginWithAPIKeyRejectsNonKeyWithoutCallingAPI(t *testing.T) {
	called := false
	setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) { called = true })

	for _, value := range []string{"eyJhbGciOi.bearer.token", "qpk_", "hunter2"} {
		if _, err := loginWithAPIKey(context.Background(), value); err == nil || !strings.Contains(err.Error(), "qpk_") {
			t.Fatalf("%q: expected a format error, got %v", value, err)
		}
	}
	if called {
		t.Fatalf("API must not be called for a malformed key")
	}
}

func TestResolveLoginAPIKeyOrder(t *testing.T) {
	oldOverride := apiKeyOverride
	t.Cleanup(func() { apiKeyOverride = oldOverride })

	t.Setenv("QUICKPOD_API_KEY", "qpk_env.secret")
	apiKeyOverride = "qpk_flag.secret"
	if key, err := resolveLoginAPIKey(); err != nil || key != "qpk_flag.secret" {
		t.Fatalf("flag should win: %q %v", key, err)
	}
	apiKeyOverride = ""
	if key, err := resolveLoginAPIKey(); err != nil || key != "qpk_env.secret" {
		t.Fatalf("env should be used: %q %v", key, err)
	}
}

func TestBearerTokenStillSentAsBearer(t *testing.T) {
	var gotAuth, gotKey string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotKey = r.Header.Get("Authorization"), r.Header.Get("X-API-Key")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	client := app.NewClient(server.URL, "legacy-session-token")
	if err := client.Get(context.Background(), "/update/auth/me", nil, true, nil); err != nil {
		t.Fatalf("get: %v", err)
	}
	if gotAuth != "Bearer legacy-session-token" || gotKey != "" {
		t.Fatalf("legacy token headers: Authorization=%q X-API-Key=%q", gotAuth, gotKey)
	}
}

func TestLoginRemovedFlagsExplainAPIKeys(t *testing.T) {
	cmd := newAuthLoginCmd()
	cmd.SetArgs([]string{"--password", "x"})
	cmd.SetOut(new(strings.Builder))
	cmd.SetErr(new(strings.Builder))
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "API key") || !strings.Contains(err.Error(), consoleAPIKeysURL) {
		t.Fatalf("expected API key guidance, got %v", err)
	}
}

func TestAPIKeyDisplayPrefixHidesSecret(t *testing.T) {
	if got := apiKeyDisplayPrefix(testAPIKey); got != "qpk_0123456789abcdef" {
		t.Fatalf("got %q", got)
	}
}

func TestMaskSecret(t *testing.T) {
	if got := maskSecret("0123456789abcdefghij"); got != "0123...ghij" {
		t.Fatalf("got %q", got)
	}
	if got := maskSecret("short-key"); got != "****" {
		t.Fatalf("a short value must be hidden whole, got %q", got)
	}
}

func TestMaskProfileSecretsHidesTheKeyAndKeepsTheRest(t *testing.T) {
	const key = "0123456789abcdefghijklmnopqrstuv"
	profile := map[string]any{"id": float64(7), "email": "a@example.test", "api_key": key, "credit": 1.5}
	maskProfileSecrets(profile)
	if got := profile["api_key"]; got != "0123...stuv" {
		t.Fatalf("api_key = %v", got)
	}
	if profile["email"] != "a@example.test" || profile["id"] != float64(7) {
		t.Fatalf("other fields changed: %v", profile)
	}
}

func TestAuthMeMasksTheKeyByDefault(t *testing.T) {
	const key = "0123456789abcdefghijklmnopqrstuv"
	setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":7,"email":"a@example.test","api_key":"` + key + `"}`))
	})
	runtimeConfig.Token = "session-token"
	apiClient.SetToken("session-token")

	for _, output := range []string{"table", "json"} {
		runtimeConfig.Output = output
		out := captureStdout(t, func() {
			cmd := newAuthMeCmd()
			cmd.SetArgs(nil)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("%s: %v", output, err)
			}
		})
		if strings.Contains(out, key) {
			t.Fatalf("%s output carries the whole key:\n%s", output, out)
		}
		if !strings.Contains(out, "0123...stuv") {
			t.Fatalf("%s output lacks the masked key:\n%s", output, out)
		}
	}

	runtimeConfig.Output = "table"
	out := captureStdout(t, func() {
		cmd := newAuthMeCmd()
		cmd.SetArgs([]string{"--show-api-key"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, key) {
		t.Fatalf("--show-api-key must print the key:\n%s", out)
	}
}

// captureStdout returns what fn prints on standard output.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	done := make(chan string)
	go func() {
		data, _ := io.ReadAll(reader)
		done <- string(data)
	}()
	fn()
	os.Stdout = old
	_ = writer.Close()
	return <-done
}
