package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBuildPodCreateRequestFromImage(t *testing.T) {
	body, err := buildPodCreateRequest(podCreateOptions{
		Image: " ghcr.io/owner/image:tag ", OfferID: 123, DiskSize: "100",
		Ports: []string{"8675/http", "22"},
		Env:   []string{"MODE=fast", `JSON={"a": "b"}`, "EMPTY=", "URL=https://h/p?a=1&b=2", "PASS=pa$$w=rd"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if body["image"] != "ghcr.io/owner/image:tag" {
		t.Errorf("image: %v", body["image"])
	}
	if _, has := body["template_uuid"]; has {
		t.Errorf("template_uuid sent with an image")
	}
	if !reflect.DeepEqual(body["ports"], []string{"8675/http", "22"}) {
		t.Errorf("ports: %v", body["ports"])
	}
	want := map[string]string{"MODE": "fast", "JSON": `{"a": "b"}`, "EMPTY": "", "URL": "https://h/p?a=1&b=2", "PASS": "pa$$w=rd"}
	if !reflect.DeepEqual(body["env"], want) {
		t.Errorf("env: %v", body["env"])
	}
}

// A request as the CLI always sent it: same fields, nothing new.
func TestBuildPodCreateRequestFromTemplateIsUnchanged(t *testing.T) {
	body, err := buildPodCreateRequest(podCreateOptions{TemplateUUID: "t-1", OfferID: 5, DiskSize: "50", DockerOptions: "-p 22:22", AltName: "n", CouponCode: "c", VolumeID: 7})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]any{"template_uuid": "t-1", "offers_id": 5, "disk_size": "50", "docker_options": "-p 22:22", "altname": "n", "coupon_code": "c", "volume_id": 7}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("body: %v", body)
	}
}

func TestBuildPodCreateRequestRefusals(t *testing.T) {
	for name, options := range map[string]podCreateOptions{
		"neither":        {OfferID: 1, DiskSize: "10"},
		"both":           {TemplateUUID: "t", Image: "ubuntu", OfferID: 1, DiskSize: "10"},
		"no disk":        {Image: "ubuntu", OfferID: 1},
		"no offer":       {Image: "ubuntu", DiskSize: "10"},
		"env without =":  {Image: "ubuntu", OfferID: 1, DiskSize: "10", Env: []string{"NOVALUE"}},
		"env no name":    {Image: "ubuntu", OfferID: 1, DiskSize: "10", Env: []string{"=x"}},
		"env line break": {Image: "ubuntu", OfferID: 1, DiskSize: "10", Env: []string{"A=one\ntwo"}},
		"empty port":     {Image: "ubuntu", OfferID: 1, DiskSize: "10", Ports: []string{" "}},
		"missing file":   {Image: "ubuntu", OfferID: 1, DiskSize: "10", EnvFiles: []string{"/no/such/file.env"}},
	} {
		if _, err := buildPodCreateRequest(options); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestEnvFileAndFlagOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pod.env")
	content := "# a comment\n\nFROM_FILE=1\nSHARED=file\r\n  SPACED = kept as is \nQUOTED=\"with quotes\"\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	body, err := buildPodCreateRequest(podCreateOptions{Image: "ubuntu", OfferID: 1, DiskSize: "10", EnvFiles: []string{path}, Env: []string{"SHARED=flag"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]string{"FROM_FILE": "1", "SHARED": "flag", "SPACED": " kept as is ", "QUOTED": `"with quotes"`}
	if !reflect.DeepEqual(body["env"], want) {
		t.Errorf("env: %#v", body["env"])
	}
	bad := filepath.Join(t.TempDir(), "bad.env")
	os.WriteFile(bad, []byte("OK=1\nnot an assignment\n"), 0600)
	if _, err := buildPodCreateRequest(podCreateOptions{Image: "ubuntu", OfferID: 1, DiskSize: "10", EnvFiles: []string{bad}}); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("bad env file: %v", err)
	}
}

func TestPodCreateEndpoint(t *testing.T) {
	for _, c := range []struct {
		kind string
		job  bool
		want string
	}{{"gpu", false, "/update/createpod"}, {"", false, "/update/createpod"}, {"gpu", true, "/update/createjob"}, {"cpu", false, "/update/createpod_cpu"}, {"CPU", true, "/update/createjob_cpu"}} {
		got, err := podCreateEndpoint(c.kind, c.job)
		if err != nil || got != c.want {
			t.Errorf("%q job=%v: %q %v", c.kind, c.job, got, err)
		}
	}
	if _, err := podCreateEndpoint("vm", false); err == nil {
		t.Errorf("kind vm accepted")
	}
}

// The command end to end against a fake API: the body that goes on the wire.
func TestPodsCreateCommandSendsImagePortsEnv(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		data, _ := io.ReadAll(r.Body)
		json.Unmarshal(data, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"success","pod_uuid":"p-1","template_uuid":"t-9"}`))
	})
	runtimeConfig.Token = testAPIKey
	apiClient.SetToken(testAPIKey)
	cmd := newPodsCreateCmd()
	cmd.SetArgs([]string{"--kind", "cpu", "--job", "--image", "owner/worker:latest", "--offer", "987", "--disk", "20", "-p", "8080/http", "-e", `Q=it's "quoted" $HOME`, "-e", "A=b,c"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("command failed: %v", err)
	}
	if gotPath != "/update/createjob_cpu" {
		t.Errorf("path %q", gotPath)
	}
	if gotBody["image"] != "owner/worker:latest" || gotBody["offers_id"] != float64(987) || gotBody["disk_size"] != "20" {
		t.Errorf("body: %v", gotBody)
	}
	env, _ := gotBody["env"].(map[string]any)
	if env["Q"] != `it's "quoted" $HOME` || env["A"] != "b,c" {
		t.Errorf("env on the wire: %v", env)
	}
	if ports, _ := gotBody["ports"].([]any); len(ports) != 1 || ports[0] != "8080/http" {
		t.Errorf("ports on the wire: %v", gotBody["ports"])
	}
}

func TestBuildMachinePauseRequest(t *testing.T) {
	body, err := buildMachinePauseRequest(15501, "until-time", 90, true, " lunch ")
	if err != nil || body["mode"] != "until_time" || body["minutes"] != 90 || body["reason"] != "lunch" || body["machine_id"] != 15501 {
		t.Errorf("until_time: %v %v", body, err)
	}
	if body, err := buildMachinePauseRequest(1, "indefinite", 0, false, ""); err != nil || len(body) != 2 {
		t.Errorf("indefinite: %v %v", body, err)
	}
	for name, c := range map[string]struct {
		mode    string
		minutes int
		set     bool
	}{"no minutes": {"until_time", 0, false}, "too long": {"until_time", 20000, true}, "minutes with idle": {"until_idle", 5, true}, "unknown": {"forever", 0, false}} {
		if _, err := buildMachinePauseRequest(1, c.mode, c.minutes, c.set, ""); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMachinesModeCommandsCallTheirRoutes(t *testing.T) {
	type call struct{ method, path, query, body string }
	var calls []call
	setupLoginTest(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.Path, r.URL.RawQuery, string(data)})
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"machine_id":15501}`))
	})
	runtimeConfig.Token = testAPIKey
	apiClient.SetToken(testAPIKey)
	run := func(cmd interface {
		SetArgs([]string)
		Execute() error
	}, args ...string) {
		t.Helper()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	run(newMachinesRentModeCmd(), "--machine-id", "15501")
	run(newMachinesRentModeCmd(), "--machine-id", "15501", "--set", "on-demand")
	run(newMachinesPauseCmd(), "--machine-id", "15501")
	run(newMachinesPauseCmd(), "--machine-id", "15501", "--mode", "until_time", "--minutes", "30")
	run(newMachinesPauseCmd(), "--machine-id", "15501", "--resume")
	run(newMachinesPauseSettingsCmd(), "--machine-id", "15501")
	run(newMachinesPauseSettingsCmd(), "--machine-id", "15501", "--resume-idle-minutes", "10", "--pause-on-apps", "false")
	want := []call{
		{"GET", "/update/machine_rent_mode", "machine_id=15501", ""},
		{"POST", "/update/machine_rent_mode", "", `{"machine_id":15501,"rent_mode":"on_demand"}`},
		{"GET", "/update/machine_pause", "machine_id=15501", ""},
		{"POST", "/update/machine_pause", "", `{"machine_id":15501,"minutes":30,"mode":"until_time"}`},
		{"DELETE", "/update/machine_pause", "machine_id=15501", ""},
		{"GET", "/update/machine_pause_settings", "machine_id=15501", ""},
		{"POST", "/update/machine_pause_settings", "", `{"machine_id":15501,"pause_on_apps":false,"resume_idle_minutes":10}`},
	}
	if len(calls) != len(want) {
		t.Fatalf("%d calls, want %d: %v", len(calls), len(want), calls)
	}
	for i := range want {
		got := calls[i]
		got.body = strings.TrimSpace(got.body)
		if got != want[i] {
			t.Errorf("call %d: %+v, want %+v", i, got, want[i])
		}
	}
}

func TestStorageVolumesCreateExplainsItself(t *testing.T) {
	cmd := newStorageVolumesCreateCmd()
	cmd.SetArgs([]string{"--server-id", "4", "--name", "datasets", "--size-gb", "250"})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "console") {
		t.Errorf("old-style create: %v", err)
	}
}
