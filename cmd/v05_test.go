package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quickpod-cli/internal/app"
)

func TestParseTTL(t *testing.T) {
	good := map[string]int{"": 0, "10m": 10, "90m": 90, "2h": 120, "1h30m": 90, "1d": 1440, "0.5d": 720, "45": 45, "30d": 43200, " 2H ": 120}
	for in, want := range good {
		if got, err := parseTTL(in); err != nil || got != want {
			t.Errorf("parseTTL(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"5m", "9", "31d", "-1h", "soon", "2w", "1h junk"} {
		if got, err := parseTTL(in); err == nil {
			t.Errorf("parseTTL(%q) accepted as %d", in, got)
		}
	}
}

func TestChooseOffer(t *testing.T) {
	items := []map[string]any{
		{"id": 1.0, "gpu_type": "NVIDIA RTX 4090", "num_gpus": 1.0, "hourly_cost": 0.50, "gpu_vram": 24564.0, "max_disk_size": 500.0},
		{"id": 2.0, "gpu_type": "NVIDIA RTX 4090", "num_gpus": 1.0, "hourly_cost": 0.42, "gpu_vram": 24564.0, "max_disk_size": 30.0},
		{"id": 3.0, "gpu_type": "NVIDIA RTX A4000", "num_gpus": 1.0, "hourly_cost": 0.13, "gpu_vram": 16376.0, "max_disk_size": 200.0},
		{"id": 4.0, "gpu_type": "NVIDIA RTX 4090", "num_gpus": 2.0, "hourly_cost": 0.95, "gpu_vram": 24564.0, "max_disk_size": 900.0},
		{"id": 5.0, "gpu_type": "NVIDIA RTX 4090", "num_gpus": 1.0, "hourly_cost": 0.42, "gpu_vram": 24564.0, "max_disk_size": 400.0},
	}
	cases := []struct {
		name string
		f    upFilter
		want int
		n    int
	}{
		{"cheapest of all", upFilter{}, 3, 5},
		{"by model", upFilter{Model: "4090"}, 2, 4},
		{"by model, needs disk: the cheapest with room, lowest id on a tie", upFilter{Model: "4090", MinDisk: 50}, 5, 3},
		{"two GPUs", upFilter{Model: "4090", MinUnits: 2}, 4, 1},
		{"memory", upFilter{MinVRAM: 20}, 2, 4},
		{"price ceiling", upFilter{Model: "4090", MaxHourly: 0.45, MinDisk: 100}, 5, 1},
	}
	for _, tc := range cases {
		got, n, ok := chooseOffer(items, tc.f)
		if !ok || got.ID != tc.want || n != tc.n {
			t.Errorf("%s: offer %d of %d (ok %v), want %d of %d", tc.name, got.ID, n, ok, tc.want, tc.n)
		}
	}
	if _, _, ok := chooseOffer(items, upFilter{Model: "5090"}); ok {
		t.Error("no 5090 in the list")
	}
}

func TestUpRentsTheCheapestWithALimit(t *testing.T) {
	var calls []string
	var body map[string]any
	setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rentable":
			w.Write([]byte(`[{"id":7,"gpu_type":"NVIDIA RTX 4090","num_gpus":1,"hourly_cost":0.6,"gpu_vram":24564,"max_disk_size":500},
				{"id":8,"gpu_type":"NVIDIA RTX 4090","num_gpus":1,"hourly_cost":0.4,"gpu_vram":24564,"max_disk_size":500}]`))
		case "/update/api/createpod":
			data, _ := io.ReadAll(r.Body)
			json.Unmarshal(data, &body)
			w.Write([]byte(`{"status":"success","pod_uuid":"p-9","stop_limit":{"set":true,"stop_at":1797910000000,"minutes_from_now":120,"basis":"time","spend_until_stop_usd":0.8}}`))
		case "/update/api/gpu_pods":
			w.Write([]byte(`[{"Names":"p-9","State":"running"}]`))
		default:
			w.WriteHeader(404)
		}
	})
	runtimeConfig.Token = testAPIKey
	apiClient.SetToken(testAPIKey)

	cmd := newUpCmd()
	cmd.SetArgs([]string{"--gpu", "4090", "--image", "ghcr.io/a/b:1", "--disk", "50", "--ttl", "2h", "--max-spend", "3"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("up: %v", err)
	}
	if strings.Join(calls, ", ") != "GET /rentable, POST /update/api/createpod, GET /update/api/gpu_pods" {
		t.Errorf("calls: %v", calls)
	}
	if body["offers_id"] != float64(8) || body["stop_after_minutes"] != float64(120) || body["max_spend_usd"] != float64(3) || body["disk_size"] != "50" {
		t.Errorf("request: %v", body)
	}

	// Without --ttl the pod still gets the default hour.
	calls, body = nil, nil
	cmd = newUpCmd()
	cmd.SetArgs([]string{"--offer", "7", "--image", "a/b:1", "--no-wait"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("up --offer: %v", err)
	}
	if body["stop_after_minutes"] != float64(60) || body["offers_id"] != float64(7) || len(calls) != 1 {
		t.Errorf("default limit: %v, calls %v", body, calls)
	}
	// --no-limit is the only way to a pod without one, and it does not mix.
	calls, body = nil, nil
	cmd = newUpCmd()
	cmd.SetArgs([]string{"--offer", "7", "--image", "a/b:1", "--no-wait", "--no-limit"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("up --no-limit: %v", err)
	}
	if _, sent := body["stop_after_minutes"]; sent {
		t.Errorf("--no-limit sent a limit: %v", body)
	}
	cmd = newUpCmd()
	cmd.SetArgs([]string{"--offer", "7", "--image", "a/b:1", "--no-limit", "--max-spend", "2"})
	if err := cmd.Execute(); err == nil {
		t.Error("--no-limit with --max-spend accepted")
	}
	// --dry-run rents nothing and needs no credential.
	calls = nil
	apiClient.SetToken("")
	runtimeConfig.Token = ""
	cmd = newUpCmd()
	cmd.SetArgs([]string{"--gpu", "4090", "--image", "a/b:1", "--dry-run"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if strings.Join(calls, ", ") != "GET /rentable" {
		t.Errorf("dry run calls: %v", calls)
	}
}

func TestPodsLimitCommand(t *testing.T) {
	var path string
	var body map[string]any
	setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		data, _ := io.ReadAll(r.Body)
		body = nil
		json.Unmarshal(data, &body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"success","pod_uuid":"p-1","stop_limit":null}`))
	})
	runtimeConfig.Token = "session-token"
	apiClient.SetToken("session-token")
	cmd := newPodsLimitCmd()
	cmd.SetArgs([]string{"--pod", "p-1", "--ttl", "90m", "--max-spend", "1.5"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if path != "/update/pod_stop_limit" || body["stop_after_minutes"] != float64(90) || body["max_spend_usd"] != 1.5 || body["pod_uuid"] != "p-1" {
		t.Errorf("session token uses the console route: %s %v", path, body)
	}
	apiClient.SetToken(testAPIKey)
	cmd = newPodsLimitCmd()
	cmd.SetArgs([]string{"--pod", "p-1", "--clear"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if path != "/update/api/pod_stop_limit" || body["clear"] != true || body["stop_after_minutes"] != nil {
		t.Errorf("an API key uses the key route: %s %v", path, body)
	}
	for _, args := range [][]string{{"--pod", "p-1"}, {"--ttl", "1h"}, {"--pod", "p-1", "--clear", "--ttl", "1h"}, {"--pod", "p-1", "--ttl", "3m"}} {
		cmd = newPodsLimitCmd()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestProfilesKeepCredentialsApart(t *testing.T) {
	oldPath, oldStored, oldActive, oldRuntime, oldProfile := configPath, storedConfig, activeProfile, runtimeConfig, profileOverride
	t.Cleanup(func() {
		configPath, storedConfig, activeProfile, runtimeConfig, profileOverride = oldPath, oldStored, oldActive, oldRuntime, oldProfile
	})
	t.Setenv("QUICKPOD_PROFILE", "")
	t.Setenv("QUICKPOD_TOKEN", "")
	t.Setenv("QUICKPOD_API_KEY", "")
	t.Setenv("QUICKPOD_BASE_URL", "")
	configPath = filepath.Join(t.TempDir(), "quickpod-cli", "config.json")

	// The default credential first.
	profileOverride = ""
	if err := initRuntime(); err != nil {
		t.Fatal(err)
	}
	runtimeConfig.Token = "qpk_default.secret"
	if err := saveRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	// Then an agent profile, which must not replace it.
	profileOverride = "agent"
	if err := initRuntime(); err != nil {
		t.Fatal(err)
	}
	if runtimeConfig.Token != "" {
		t.Fatalf("a new profile starts without a credential, got one")
	}
	runtimeConfig.Token = "qpk_agent.secret"
	if err := saveRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	stored, err := app.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Token != "qpk_default.secret" || stored.Profiles["agent"].Token != "qpk_agent.secret" {
		t.Fatalf("stored: default %q, agent %q", stored.Token, stored.Profiles["agent"].Token)
	}
	if info, _ := os.Stat(configPath); info.Mode().Perm() != 0o600 {
		t.Errorf("config permissions %o", info.Mode().Perm())
	}
	if info, _ := os.Stat(filepath.Dir(configPath)); info.Mode().Perm() != 0o700 {
		t.Errorf("config folder permissions %o", info.Mode().Perm())
	}
	// Each profile reads back its own; the environment picks one too.
	profileOverride = ""
	if err := initRuntime(); err != nil || runtimeConfig.Token != "qpk_default.secret" {
		t.Errorf("default: %q %v", runtimeConfig.Token, err)
	}
	t.Setenv("QUICKPOD_PROFILE", "agent")
	if err := initRuntime(); err != nil || runtimeConfig.Token != "qpk_agent.secret" {
		t.Errorf("agent by environment: %q %v", runtimeConfig.Token, err)
	}
	profileOverride = "../../etc"
	if err := initRuntime(); err == nil {
		t.Error("a profile name with a path accepted")
	}
	if got := credentialKind("qpk_agent.secret"); got != "API key" || strings.Contains(got, "secret") {
		t.Errorf("credentialKind: %q", got)
	}
}

func TestValidAgentKeyShape(t *testing.T) {
	if !validAgentKeyShape(testAPIKey) {
		t.Error("a real key shape refused")
	}
	for _, bad := range []string{"", "qpk_", "qpk_abc", "Bearer " + testAPIKey, "qpk_0123456789abcdef.c2Vj cmV0", "qpk_0123456789abcdef.c2VjcmV0\r\nX-Injected: 1", "sk-0123456789abcdef.c2VjcmV0LXZhbHVl", "qpk_0123456789abcdef." + strings.Repeat("a", 300)} {
		if validAgentKeyShape(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPodsLogsWaitsForTheText(t *testing.T) {
	oldInterval := podLogInterval
	podLogInterval = time.Millisecond
	defer func() { podLogInterval = oldInterval }()
	var paths []string
	lists := 0
	silent := false
	setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/update/podlogs_cpu", "/update/api/podlogs":
			w.Write([]byte(`{"message":"Pod logs fetched"}`))
		case "/mypods_cpu", "/update/api/gpu_pods":
			lists++
			if silent || lists < 3 {
				w.Write([]byte(`[{"Names":"p-1","action":"logs","command_successful":false,"logs":"No Logs","responselog":"old line","output":"output of an earlier command"}]`))
				return
			}
			w.Write([]byte(`[{"Names":"p-1","action":"logs","command_successful":true,"logs":"No Logs","responselog":"tail only","output":"line one\r\n\u001b[31mred\u001b[0m\ttab\u0007\n"}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	run := func(args ...string) (string, string, error) {
		var out, errOut bytes.Buffer
		cmd := newPodsLogsCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), errOut.String(), err
	}

	runtimeConfig.Token = "session-token"
	apiClient.SetToken("session-token")
	out, errOut, err := run("--pod", "p-1", "--kind", "cpu")
	if err != nil {
		t.Fatal(err)
	}
	if out != "line one\n[31mred[0m\ttab\n" || errOut != "" {
		t.Errorf("fresh log, control characters removed: %q / %q", out, errOut)
	}
	if lists != 3 || paths[0] != "/update/podlogs_cpu" || paths[1] != "/mypods_cpu" {
		t.Errorf("queued, then polled until delivered: %d %v", lists, paths)
	}

	// An API key uses the key routes; --raw keeps the text as stored.
	paths, lists = nil, 2
	apiClient.SetToken(testAPIKey)
	out, _, err = run("--pod", "p-1", "--raw")
	if err != nil || !strings.Contains(out, "\x1b[31m") || paths[0] != "/update/api/podlogs" || paths[1] != "/update/api/gpu_pods" {
		t.Errorf("key routes and raw text: %q %v %v", out, paths, err)
	}

	// A machine that does not deliver: the last log, and a note on stderr.
	silent = true
	out, errOut, err = run("--pod", "p-1", "--wait", "5ms")
	if err != nil || out != "old line\n" || !strings.Contains(errOut, "has not delivered") {
		t.Errorf("silent machine: %q / %q / %v", out, errOut, err)
	}
	if _, _, err = run("--pod", "p-2", "--wait", "5ms"); err == nil || !strings.Contains(err.Error(), "--kind cpu") {
		t.Errorf("unknown pod: %v", err)
	}
	if _, _, err = run("--wait", "5ms"); err == nil {
		t.Error("no pod accepted")
	}
}
