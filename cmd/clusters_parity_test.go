package cmd

import (
	"testing"

	"quickpod-cli/internal/app"
)

func TestCredentialPathSendsClusterRoutesToTheKeyForm(t *testing.T) {
	saved := apiClient
	defer func() { apiClient = saved }()

	apiClient = &app.Client{Token: "qpk_test"}
	if got := credentialPath("/update/auth/pod_clusters/12/jobs"); got != "/update/api/pod_clusters/12/jobs" {
		t.Fatalf("got %q", got)
	}
	if got := credentialPath("/update/auth/pod_clusters"); got != "/update/api/pod_clusters" {
		t.Fatalf("got %q", got)
	}
	if got := credentialPath("/update/auth/pod_clusters_other"); got != "/update/auth/pod_clusters_other" {
		t.Fatalf("another route must not be rewritten, got %q", got)
	}
	if got := credentialPath("/update/auth/secrets"); got != "/update/auth/secrets" {
		t.Fatalf("got %q", got)
	}
	apiClient = &app.Client{Token: "session.token"}
	if got := credentialPath("/update/auth/pod_clusters/12"); got != "/update/auth/pod_clusters/12" {
		t.Fatalf("a session keeps the console route, got %q", got)
	}
}

func TestParseJobHeaderFlags(t *testing.T) {
	got, err := parseJobHeaderFlags([]string{"Authorization: Bearer a:b", "X-Api-Key:k"})
	if err != nil || got["Authorization"] != "Bearer a:b" || got["X-Api-Key"] != "k" {
		t.Fatalf("headers not parsed: %v %v", got, err)
	}
	for _, bad := range []string{"no-colon", ": value", "Bad Name: v"} {
		if _, err := parseJobHeaderFlags([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
