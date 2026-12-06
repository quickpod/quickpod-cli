package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPodsAccessCommandsCallTheirRoutes(t *testing.T) {
	type call struct{ method, path, query, body string }
	var calls []call
	authedFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.Path, r.URL.RawQuery, strings.TrimSpace(string(data))})
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"pod_uuid":"p-1","state":"running","default":"private","your_address":"203.0.113.7",
			"ports":[{"port":46556,"purpose":"ssh","public":false},{"port":46557,"container_port":80,"purpose":"workload","public":true}],
			"allowed_addresses":[{"address":"203.0.113.7","note":"office","expires_at":"2026-12-07T00:00:00Z","created_at":"2026-12-06T00:00:00Z"}],
			"ssh":{"command":"ssh -p 46556 user@198.51.100.1","open_from_your_address":true}}`))
	})
	run := func(args ...string) {
		t.Helper()
		cmd := newPodsAccessCmd()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	run("show", "--pod", "p-1")
	run("allow", "--pod", "p-1")
	run("allow", "--pod", "p-1", "--address", "203.0.113.7", "--hours", "8", "--note", " office ")
	run("revoke", "--pod", "p-1", "--address", "all")
	run("public", "--pod", "p-1", "--port", "46557")
	run("public", "--pod", "p-1", "--port", "46557", "--off")
	run("link", "--pod", "p-1", "--port", "46557")
	want := []call{
		{"GET", "/update/pod_ports", "pod_uuid=p-1", ""},
		{"POST", "/update/pod_ports/allow", "", `{"address":"","pod_uuid":"p-1"}`},
		{"POST", "/update/pod_ports/allow", "", `{"address":"203.0.113.7","hours":8,"note":"office","pod_uuid":"p-1"}`},
		{"POST", "/update/pod_ports/revoke", "", `{"address":"all","pod_uuid":"p-1"}`},
		{"POST", "/update/pod_ports/public", "", `{"pod_uuid":"p-1","port":46557,"public":true}`},
		{"POST", "/update/pod_ports/public", "", `{"pod_uuid":"p-1","port":46557,"public":false}`},
		{"POST", "/update/pod_ports/link", "", `{"pod_uuid":"p-1","port":46557}`},
	}
	if len(calls) != len(want) {
		t.Fatalf("%d calls, want %d", len(calls), len(want))
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Errorf("call %d: %+v, want %+v", i, calls[i], want[i])
		}
	}
}

func TestPodsAccessRefusalsBeforeAnyRequest(t *testing.T) {
	called := false
	authedFakeAPI(t, func(w http.ResponseWriter, r *http.Request) { called = true })
	for name, args := range map[string][]string{
		"show no pod":    {"show"},
		"revoke no addr": {"revoke", "--pod", "p-1"},
		"public no port": {"public", "--pod", "p-1"},
		"link bad port":  {"link", "--pod", "p-1", "--port", "70000"},
		"negative hours": {"allow", "--pod", "p-1", "--hours", "-1"},
	} {
		cmd := newPodsAccessCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if called {
		t.Errorf("a refused command reached the API")
	}
}

func TestPodAccessRows(t *testing.T) {
	var response map[string]any
	json.Unmarshal([]byte(`{"pod_uuid":"p-1","state":"running","default":"private","your_address":"203.0.113.7",
		"ports":[{"port":46556,"purpose":"ssh","public":false},{"port":46557,"container_port":80,"purpose":"workload","public":true}],
		"allowed_addresses":[],"ssh":{"command":"ssh -p 46556 user@198.51.100.1","open_from_your_address":false}}`), &response)
	text := ""
	for _, row := range podAccessRows(response) {
		text += strings.Join(row, " | ") + "\n"
	}
	for _, want := range []string{"port 46556 | private | ssh", "port 46557 | public | workload (container port 80)", "allowed | - | no address is allowed", "ssh -p 46556 user@198.51.100.1 | closed to your address"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestPodsSSHKeyWritesAPrivateFile(t *testing.T) {
	const key = "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----"
	authedFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mypods_cpu" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "pod_uuid": "p-1", "ssh_private_key": key}, {"id": 8, "pod_uuid": "p-2", "ssh_private_key": ""}})
	})
	dir := t.TempDir()
	out := filepath.Join(dir, "pod.pem")
	run := func(args ...string) error {
		cmd := newPodsSSHKeyCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	if err := run("--kind", "cpu", "--pod", "p-1", "--out", out); err != nil {
		t.Fatalf("ssh-key failed: %v", err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", info, err)
	}
	data, _ := os.ReadFile(out)
	if string(data) != key+"\n" {
		t.Errorf("file content: %q", data)
	}
	// An existing file is kept without --force, replaced with it.
	if err := run("--kind", "cpu", "--pod", "p-1", "--out", out); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("overwrite without --force: %v", err)
	}
	os.WriteFile(out, []byte("old"), 0o644)
	if err := run("--kind", "cpu", "--pod", "p-1", "--out", out, "--force"); err != nil {
		t.Fatalf("--force failed: %v", err)
	}
	info, _ = os.Stat(out)
	data, _ = os.ReadFile(out)
	if info.Mode().Perm() != 0o600 || string(data) != key+"\n" {
		t.Errorf("after --force: mode %o, content %q", info.Mode().Perm(), data)
	}
	if err := run("--kind", "cpu", "--pod", "p-2", "--out", filepath.Join(dir, "x")); err == nil {
		t.Errorf("a pod without a key gave a file")
	}
	if err := run("--kind", "cpu", "--pod", "nope"); err == nil || !strings.Contains(err.Error(), "--kind gpu") {
		t.Errorf("unknown pod: %v", err)
	}
}
