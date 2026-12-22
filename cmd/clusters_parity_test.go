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
