package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testOAuth() *OAuth {
	return &OAuth{
		Resource:              "https://mcp.example/mcp",
		AuthorizationEndpoint: "https://console.example/oauth/authorize",
		TokenEndpoint:         "https://api.example/update/mcp_oauth/token",
		RegistrationEndpoint:  "https://api.example/update/mcp_oauth/register",
		RevocationEndpoint:    "https://api.example/update/mcp_oauth/revoke",
		Scopes:                []string{"pods:read", "pods:write"},
	}
}

func TestOAuthValidate(t *testing.T) {
	if err := testOAuth().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*OAuth){
		"no resource":         func(o *OAuth) { o.Resource = "" },
		"http resource":       func(o *OAuth) { o.Resource = "http://mcp.example/mcp" },
		"resource with query": func(o *OAuth) { o.Resource = "https://mcp.example/mcp?x=1" },
		"resource fragment":   func(o *OAuth) { o.Resource = "https://mcp.example/mcp#x" },
		"no token endpoint":   func(o *OAuth) { o.TokenEndpoint = "" },
		"no registration":     func(o *OAuth) { o.RegistrationEndpoint = "" },
		"relative authorize":  func(o *OAuth) { o.AuthorizationEndpoint = "/oauth/authorize" },
		"http revoke":         func(o *OAuth) { o.RevocationEndpoint = "http://api.example/revoke" },
		"user in the address": func(o *OAuth) { o.TokenEndpoint = "https://u@api.example/token" },
	} {
		o := testOAuth()
		change(o)
		if err := o.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	o := testOAuth()
	o.RevocationEndpoint = ""
	o.Resource = "http://localhost:8765/mcp"
	if err := o.Validate(); err != nil {
		t.Errorf("localhost without revocation: %v", err)
	}
}

func TestOAuthDocuments(t *testing.T) {
	o := testOAuth()
	mux := http.NewServeMux()
	o.Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	get := func(path string) (*http.Response, map[string]any) {
		t.Helper()
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		doc := map[string]any{}
		if resp.StatusCode == 200 {
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("%s: not JSON: %s", path, raw)
			}
		}
		return resp, doc
	}

	if got := o.ResourceMetadataURL(); got != "https://mcp.example/.well-known/oauth-protected-resource/mcp" {
		t.Fatalf("resource metadata address: %s", got)
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		resp, doc := get(path)
		servers, _ := doc["authorization_servers"].([]any)
		if resp.StatusCode != 200 || doc["resource"] != "https://mcp.example/mcp" || len(servers) != 1 || servers[0] != "https://mcp.example" {
			t.Errorf("%s: %d %v", path, resp.StatusCode, doc)
		}
		if resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s: headers %v", path, resp.Header)
		}
	}
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-authorization-server/mcp"} {
		resp, doc := get(path)
		if resp.StatusCode != 200 || doc["issuer"] != "https://mcp.example" ||
			doc["authorization_endpoint"] != o.AuthorizationEndpoint || doc["token_endpoint"] != o.TokenEndpoint ||
			doc["registration_endpoint"] != o.RegistrationEndpoint || doc["revocation_endpoint"] != o.RevocationEndpoint {
			t.Errorf("%s: %d %v", path, resp.StatusCode, doc)
		}
		// PKCE with S256 and nothing weaker; public clients; the code flow only.
		for field, want := range map[string]string{"code_challenge_methods_supported": "S256", "token_endpoint_auth_methods_supported": "none",
			"response_types_supported": "code", "grant_types_supported": "authorization_code"} {
			list, _ := doc[field].([]any)
			if len(list) != 1 || list[0] != want {
				t.Errorf("%s: %s = %v", path, field, doc[field])
			}
		}
	}
	if resp, _ := get("/.well-known/openid-configuration"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an OpenID document is served: %d", resp.StatusCode)
	}
	// The documents are read, never written.
	resp, err := http.Post(server.URL+"/.well-known/oauth-authorization-server", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST to a document: %d", resp.StatusCode)
	}
}

func TestHTTPChallengeNamesTheResourceDocument(t *testing.T) {
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	with := httpTest(t, HTTPOptions{ResourceMetadataURL: testOAuth().ResourceMetadataURL()})
	resp, _ := post(t, with.URL, nil, ping)
	want := `Bearer realm="quickpod-mcp", resource_metadata="https://mcp.example/.well-known/oauth-protected-resource/mcp"`
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != want {
		t.Errorf("with OAuth: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	// A key still works exactly as before.
	if resp, _ := post(t, with.URL, map[string]string{"Authorization": "Bearer qpk_abc.def"}, ping); resp.StatusCode != 200 {
		t.Errorf("key with OAuth announced: %d", resp.StatusCode)
	}
	without := httpTest(t, HTTPOptions{})
	resp, _ = post(t, without.URL, nil, ping)
	if got := resp.Header.Get("WWW-Authenticate"); got != `Bearer realm="quickpod-mcp"` {
		t.Errorf("without OAuth: %q", got)
	}
}
