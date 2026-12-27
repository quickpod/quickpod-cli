package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// OAuth tells MCP clients how a person signs in instead of pasting a key:
// the two discovery documents of the MCP authorization rules (RFC 9728 for
// this server, RFC 8414 for the authorization server) and the pointer to
// them in the 401 answer.
//
// This server stays what it was: it publishes two fixed documents and
// nothing else. It issues nothing, stores nothing and holds no secret; the
// sign-in itself happens at the addresses the documents name, and what comes
// back to this server is a bearer credential like any other.
type OAuth struct {
	// Resource is this endpoint's public address (https://host/path).
	Resource string
	// The authorization server's endpoints. They may be on other hosts.
	AuthorizationEndpoint string
	TokenEndpoint         string
	RegistrationEndpoint  string
	RevocationEndpoint    string // optional
	// Scopes the access token carries, for the documents only.
	Scopes []string
	// Documentation: a page for people (optional).
	Documentation string
}

func httpsURL(name, raw string, required bool) (*url.URL, error) {
	if raw == "" {
		if required {
			return nil, fmt.Errorf("%s is required", name)
		}
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("%s: not an absolute address without fragment: %q", name, raw)
	}
	loopback := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return nil, fmt.Errorf("%s: must be https (http only on localhost): %q", name, raw)
	}
	return u, nil
}

// Validate checks the addresses.
func (o *OAuth) Validate() error {
	resource, err := httpsURL("resource", o.Resource, true)
	if err != nil {
		return err
	}
	if resource.RawQuery != "" {
		return fmt.Errorf("resource: no query allowed: %q", o.Resource)
	}
	for name, raw := range map[string]string{"authorization endpoint": o.AuthorizationEndpoint, "token endpoint": o.TokenEndpoint, "registration endpoint": o.RegistrationEndpoint} {
		if _, err := httpsURL(name, raw, true); err != nil {
			return err
		}
	}
	_, err = httpsURL("revocation endpoint", o.RevocationEndpoint, false)
	return err
}

// Issuer is the authorization server's name: this endpoint's origin, where
// its metadata document is published.
func (o *OAuth) Issuer() string {
	u, err := url.Parse(o.Resource)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (o *OAuth) resourcePath() string {
	u, err := url.Parse(o.Resource)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.EscapedPath(), "/")
}

// ResourceMetadataURL is where the document about this server is: what the
// 401 answer points to.
func (o *OAuth) ResourceMetadataURL() string {
	return o.Issuer() + "/.well-known/oauth-protected-resource" + o.resourcePath()
}

func (o *OAuth) resourceDocument() map[string]any {
	doc := map[string]any{
		"resource":                 o.Resource,
		"authorization_servers":    []string{o.Issuer()},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "QuickPod",
	}
	if len(o.Scopes) > 0 {
		doc["scopes_supported"] = o.Scopes
	}
	if o.Documentation != "" {
		doc["resource_documentation"] = o.Documentation
	}
	return doc
}

func (o *OAuth) serverDocument() map[string]any {
	doc := map[string]any{
		"issuer":                                         o.Issuer(),
		"authorization_endpoint":                         o.AuthorizationEndpoint,
		"token_endpoint":                                 o.TokenEndpoint,
		"registration_endpoint":                          o.RegistrationEndpoint,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"authorization_response_iss_parameter_supported": true,
	}
	if o.RevocationEndpoint != "" {
		doc["revocation_endpoint"] = o.RevocationEndpoint
		doc["revocation_endpoint_auth_methods_supported"] = []string{"none"}
	}
	if len(o.Scopes) > 0 {
		doc["scopes_supported"] = o.Scopes
	}
	if o.Documentation != "" {
		doc["service_documentation"] = o.Documentation
	}
	return doc
}

// Register adds the discovery documents to the mux. Clients look in more
// than one place (with and without the endpoint's path), so each document
// is served at both.
func (o *OAuth) Register(mux *http.ServeMux) {
	resource := documentHandler(o.resourceDocument())
	server := documentHandler(o.serverDocument())
	mux.Handle("/.well-known/oauth-protected-resource", resource)
	mux.Handle("/.well-known/oauth-authorization-server", server)
	if path := o.resourcePath(); path != "" {
		mux.Handle("/.well-known/oauth-protected-resource"+path, resource)
		mux.Handle("/.well-known/oauth-authorization-server"+path, server)
	}
}

// documentHandler serves one fixed public JSON document. Any page may read
// it (it says nothing that is not public), so it carries the CORS header a
// browser-based client needs; it never takes a credential.
func documentHandler(document map[string]any) http.Handler {
	body, err := json.Marshal(document)
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "public, max-age=300")
			if r.Method == http.MethodGet {
				_, _ = w.Write(body)
			}
		case http.MethodOptions:
			w.Header().Set("Access-Control-Allow-Methods", "GET")
			w.Header().Set("Access-Control-Allow-Headers", "MCP-Protocol-Version")
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}
