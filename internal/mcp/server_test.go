package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testServer() *Server {
	return &Server{Name: "test", Version: "1", Tools: []Tool{
		{
			Name: "echo", Description: "says it back", ReadOnly: true,
			InputSchema: map[string]any{"type": "object", "required": []string{"text"}, "properties": map[string]any{
				"text":  map[string]any{"type": "string"},
				"times": map[string]any{"type": "integer"},
				"kind":  map[string]any{"type": "string", "enum": []string{"a", "b"}},
			}},
			Handler: func(ctx context.Context, args map[string]any) (any, error) {
				return map[string]any{"said": args["text"]}, nil
			},
		},
		{
			Name: "refuse", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(ctx context.Context, args map[string]any) (any, error) {
				return nil, Errorf("not allowed: %s", "budget used")
			},
		},
		{
			Name: "break", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(ctx context.Context, args map[string]any) (any, error) {
				return nil, errors.New("dial tcp 10.0.0.5:5432: secret-internal-detail")
			},
		},
	}}
}

func call(t *testing.T, s *Server, message string) map[string]any {
	t.Helper()
	raw := s.HandleMessage(context.Background(), []byte(message))
	if raw == nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("answer is not JSON: %s", raw)
	}
	return out
}

func TestInitializeAndList(t *testing.T) {
	s := testServer()
	out := call(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`)
	result := out["result"].(map[string]any)
	if result["protocolVersion"] != "2025-03-26" {
		t.Errorf("a known version is echoed, got %v", result["protocolVersion"])
	}
	out = call(t, s, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if got := out["result"].(map[string]any)["protocolVersion"]; got != protocolVersions[0] {
		t.Errorf("an unknown version gets the newest, got %v", got)
	}
	if call(t, s, `{"jsonrpc":"2.0","method":"notifications/initialized"}`) != nil {
		t.Error("a notification gets no answer")
	}
	out = call(t, s, `{"jsonrpc":"2.0","id":"x","method":"tools/list"}`)
	tools := out["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 3 || out["id"] != "x" {
		t.Fatalf("tools: %v", out)
	}
	first := tools[0].(map[string]any)
	if first["name"] != "echo" || first["inputSchema"] == nil || first["annotations"].(map[string]any)["readOnlyHint"] != true {
		t.Errorf("tool entry: %v", first)
	}
	if out := call(t, s, `{"jsonrpc":"2.0","id":3,"method":"ping"}`); out["result"] == nil {
		t.Errorf("ping: %v", out)
	}
}

func TestToolCalls(t *testing.T) {
	s := testServer()
	text := func(out map[string]any) (string, bool) {
		result := out["result"].(map[string]any)
		return result["content"].([]any)[0].(map[string]any)["text"].(string), result["isError"].(bool)
	}
	got, isErr := text(call(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`))
	if isErr || !strings.Contains(got, `"said": "hi"`) {
		t.Errorf("echo: %q %v", got, isErr)
	}
	for name, message := range map[string]string{
		"missing required": `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{}}}`,
		"unknown argument": `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","docker_options":"--privileged"}}}`,
		"wrong type":       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":5}}}`,
		"not an integer":   `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","times":1.5}}}`,
		"not in the enum":  `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","kind":"c"}}}`,
	} {
		if _, isErr := text(call(t, s, message)); !isErr {
			t.Errorf("%s: accepted", name)
		}
	}
	got, isErr = text(call(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"refuse"}}`))
	if !isErr || got != "not allowed: budget used" {
		t.Errorf("a refusal is shown to the model: %q", got)
	}
	got, isErr = text(call(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"break"}}`))
	if !isErr || strings.Contains(got, "secret-internal-detail") || strings.Contains(got, "10.0.0.5") {
		t.Errorf("an internal error must not reach the model: %q", got)
	}
	if out := call(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`); out["error"] == nil {
		t.Errorf("unknown tool: %v", out)
	}
}

func TestBadMessages(t *testing.T) {
	s := testServer()
	if out := call(t, s, `{not json`); out["error"].(map[string]any)["code"] != float64(codeParseError) {
		t.Errorf("parse error: %v", out)
	}
	if out := call(t, s, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`); out["error"] == nil {
		t.Errorf("batch: %v", out)
	}
	if out := call(t, s, `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`); out["error"].(map[string]any)["code"] != float64(codeMethodNotFound) {
		t.Errorf("unknown method: %v", out)
	}
	if out := call(t, s, `{"jsonrpc":"1.0","id":1,"method":"ping"}`); out["error"] == nil {
		t.Errorf("wrong version: %v", out)
	}
}

func TestServeStdio(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"text":"` + strings.Repeat("x", 200000) + `"}}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`) // no newline at the end
	var out bytes.Buffer
	if err := testServer().ServeStdio(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d answers, want 3 (one message was a notification)", len(lines))
	}
	for i, id := range []string{`"id":1`, `"id":2`, `"id":3`} {
		if !strings.Contains(lines[i], id) {
			t.Errorf("answer %d: %.80s", i, lines[i])
		}
	}
	// A message over the size limit is dropped; the ones after it are answered.
	in = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping","params":"` + strings.Repeat("x", MaxMessageBytes+10) + `"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n")
	out.Reset()
	if err := testServer().ServeStdio(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); strings.Count(got, "\n") != 0 || !strings.Contains(got, `"id":2`) {
		t.Errorf("after an oversized message: %.120s", got)
	}
}

func httpTest(t *testing.T, opts HTTPOptions) *httptest.Server {
	t.Helper()
	if opts.NewServer == nil {
		opts.NewServer = func(credential string) *Server { return testServer() }
	}
	if opts.ValidCredential == nil {
		opts.ValidCredential = func(c string) bool { return strings.HasPrefix(c, "qpk_") }
	}
	server := httptest.NewServer(HTTPHandler(opts))
	t.Cleanup(server.Close)
	return server
}

func post(t *testing.T, url string, headers map[string]string, body string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp, buf.String()
}

func TestHTTP(t *testing.T) {
	var seen string
	server := httpTest(t, HTTPOptions{
		AllowedOrigins: []string{"https://ok.example"},
		NewServer: func(credential string) *Server {
			seen = credential
			return testServer()
		},
	})
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	key := map[string]string{"Authorization": "Bearer qpk_abc.def"}

	resp, body := post(t, server.URL, key, ping)
	if resp.StatusCode != 200 || !strings.Contains(body, `"result"`) || seen != "qpk_abc.def" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("ping: %d %s (credential %q)", resp.StatusCode, body, seen)
	}
	if resp, _ := post(t, server.URL, map[string]string{"X-API-Key": "qpk_abc.def"}, ping); resp.StatusCode != 200 {
		t.Errorf("X-API-Key: %d", resp.StatusCode)
	}
	if resp, _ := post(t, server.URL, key, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); resp.StatusCode != http.StatusAccepted {
		t.Errorf("notification: %d", resp.StatusCode)
	}
	for name, headers := range map[string]map[string]string{
		"no credential":           {},
		"not a QuickPod key":      {"Authorization": "Bearer something-else"},
		"basic auth":              {"Authorization": "Basic cXBrXzp4"},
		"key in the wrong scheme": {"Authorization": "qpk_abc.def"},
	} {
		resp, _ := post(t, server.URL, headers, ping)
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") == "" {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	// The key is never read from the URL.
	if resp, _ := post(t, server.URL+"?api_key=qpk_abc.def&token=qpk_abc.def", nil, ping); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("key in the URL: %d", resp.StatusCode)
	}
	if resp, _ := post(t, server.URL, map[string]string{"Authorization": "Bearer qpk_abc.def", "Origin": "https://evil.example"}, ping); resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign origin: %d", resp.StatusCode)
	}
	if resp, _ := post(t, server.URL, map[string]string{"Authorization": "Bearer qpk_abc.def", "Origin": "https://ok.example"}, ping); resp.StatusCode != 200 {
		t.Errorf("allowed origin: %d", resp.StatusCode)
	}
	if resp, _ := post(t, server.URL, map[string]string{"Authorization": "Bearer qpk_abc.def", "Content-Type": "text/plain"}, ping); resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("content type: %d", resp.StatusCode)
	}
	if resp, _ := post(t, server.URL, key, `{"jsonrpc":"2.0","id":1,"method":"ping","params":"`+strings.Repeat("x", MaxMessageBytes)+`"}`); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized: %d", resp.StatusCode)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut} {
		req, _ := http.NewRequest(method, server.URL, nil)
		req.Header.Set("Authorization", "Bearer qpk_abc.def")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", method, resp.StatusCode)
		}
	}
}

func TestHTTPRateLimits(t *testing.T) {
	server := httpTest(t, HTTPOptions{RequestsPerMinute: 3})
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	// Stay inside one clock minute.
	if time.Now().Second() > 55 {
		time.Sleep(6 * time.Second)
	}
	codes := []int{}
	for i := 0; i < 5; i++ {
		resp, _ := post(t, server.URL, map[string]string{"Authorization": "Bearer qpk_one.x"}, ping)
		codes = append(codes, resp.StatusCode)
	}
	if codes[2] != 200 || codes[3] != http.StatusTooManyRequests || codes[4] != http.StatusTooManyRequests {
		t.Errorf("per key: %v", codes)
	}
	// Another key from the same address still has its own allowance (the address allows twice as much).
	if resp, _ := post(t, server.URL, map[string]string{"Authorization": "Bearer qpk_two.x"}, ping); resp.StatusCode != 200 {
		t.Errorf("second key: %d", resp.StatusCode)
	}
	// Callers without a key run out too.
	last := 0
	for i := 0; i < 40; i++ {
		resp, _ := post(t, server.URL, nil, ping)
		last = resp.StatusCode
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("unauthenticated flood ends with %d", last)
	}
}

func TestRateLimiterWindow(t *testing.T) {
	l := newRateLimiter(2)
	now := time.Unix(1_800_000_000, 0)
	if !l.allowAt("a", now) || !l.allowAt("a", now) || l.allowAt("a", now) {
		t.Error("two per minute")
	}
	if !l.allowAt("a", now.Add(61*time.Second)) {
		t.Error("the next minute starts fresh")
	}
	if credentialFingerprint("qpk_abc.def") == "qpk_abc.def" || len(credentialFingerprint("qpk_abc.def")) != 16 {
		t.Error("the limiter must not keep the credential")
	}
}
