package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quickpod-cli/internal/volumekey"
)

const testVolumePassphrase = "  a passphrase with spaces, kept as typed  "

func passphraseFile(t *testing.T, passphrase string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(path, []byte(passphrase+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func authedFakeAPI(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	setupLoginTest(t, handler)
	runtimeConfig.Token = testAPIKey
	apiClient.SetToken(testAPIKey)
}

func TestVolumeCreateSendsOnlyWrappedMaterial(t *testing.T) {
	var body map[string]any
	var raw string
	authedFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		raw = string(data)
		json.Unmarshal(data, &body)
		if r.Method != http.MethodPost || r.URL.Path != "/update/user_volumes" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id":42,"name":"datasets","size_gb":100,"status":"active","region":"eu","wrapped_key":"x"}`))
	})
	cmd := newStorageVolumesCreateCmd()
	cmd.SetArgs([]string{"--name", "datasets", "--size-gb", "100", "--region", "EU", "--passphrase-file", passphraseFile(t, testVolumePassphrase)})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	// Exactly the fields the API takes (it refuses unknown ones).
	want := []string{"kdf", "kdf_iterations", "key_nonce", "key_salt", "name", "region", "size_gb", "wrapped_key"}
	if len(body) != len(want) {
		t.Errorf("fields sent: %v", body)
	}
	for _, field := range want {
		if _, ok := body[field]; !ok {
			t.Errorf("field %s missing", field)
		}
	}
	if body["name"] != "datasets" || body["size_gb"] != float64(100) || body["region"] != "eu" {
		t.Errorf("body: %v", body)
	}
	if strings.Contains(raw, strings.TrimSpace(testVolumePassphrase)) {
		t.Errorf("the passphrase is in the request")
	}
	// The material opens with the passphrase as typed, and not when trimmed.
	material := volumekey.Material{
		WrappedKey: body["wrapped_key"].(string), KeySalt: body["key_salt"].(string), KeyNonce: body["key_nonce"].(string),
		KDF: body["kdf"].(string), KDFIterations: int(body["kdf_iterations"].(float64)),
	}
	key, err := volumekey.Unwrap(material, testVolumePassphrase)
	if err != nil || len(key) != 32 {
		t.Fatalf("the material does not open: %v", err)
	}
	if encoded, _ := volumekey.EncodeKey(key); strings.Contains(raw, encoded) {
		t.Errorf("the key itself is in the request")
	}
	if _, err := volumekey.Unwrap(material, strings.TrimSpace(testVolumePassphrase)); err == nil {
		t.Errorf("the passphrase was trimmed before use")
	}
}

func TestVolumeCreateRefusals(t *testing.T) {
	called := false
	authedFakeAPI(t, func(w http.ResponseWriter, r *http.Request) { called = true })
	good := passphraseFile(t, "long enough passphrase")
	for name, args := range map[string][]string{
		"bad name":         {"--name", "../x", "--size-gb", "10", "--passphrase-file", good},
		"no size":          {"--name", "ok", "--passphrase-file", good},
		"bad region":       {"--name", "ok", "--size-gb", "10", "--region", "asia", "--passphrase-file", good},
		"short passphrase": {"--name", "ok", "--size-gb", "10", "--passphrase-file", passphraseFile(t, "short")},
		"missing file":     {"--name", "ok", "--size-gb", "10", "--passphrase-file", "/no/such/file"},
	} {
		cmd := newStorageVolumesCreateCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if called {
		t.Errorf("a refused create reached the API")
	}
}

// volumeAPI serves one volume wrapped with testVolumePassphrase and records
// the requests after the volume lookup.
func volumeAPI(t *testing.T) (key string, calls *[]map[string]any, paths *[]string) {
	t.Helper()
	raw, _ := volumekey.GenerateKey()
	material, err := volumekey.Wrap(raw, testVolumePassphrase)
	if err != nil {
		t.Fatal(err)
	}
	key, _ = volumekey.EncodeKey(raw)
	calls, paths = &[]map[string]any{}, &[]string{}
	authedFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/update/user_volumes/42" {
			json.NewEncoder(w).Encode(map[string]any{"id": 42, "name": "datasets", "status": "active",
				"wrapped_key": material.WrappedKey, "key_salt": material.KeySalt, "key_nonce": material.KeyNonce,
				"kdf": material.KDF, "kdf_iterations": material.KDFIterations})
			return
		}
		if strings.Contains(r.URL.RawQuery, "volume_key") {
			t.Errorf("the key is in a URL: %s", r.URL.RawQuery)
		}
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(data, &body)
		*calls = append(*calls, body)
		*paths = append(*paths, r.Method+" "+r.URL.Path)
		w.Write([]byte(`{"status":"success","pod_uuid":"p-1"}`))
	})
	return key, calls, paths
}

func TestPodsCreateAttachesAVolume(t *testing.T) {
	key, calls, paths := volumeAPI(t)
	cmd := newPodsCreateCmd()
	cmd.SetArgs([]string{"--kind", "gpu", "--image", "owner/image:tag", "--offer", "5", "--disk", "50", "--volume-id", "42", "--volume-passphrase-file", passphraseFile(t, testVolumePassphrase)})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if len(*calls) != 1 || (*paths)[0] != "POST /update/api/createpod" {
		t.Fatalf("calls: %v", *paths)
	}
	body := (*calls)[0]
	if body["volume_id"] != float64(42) || body["volume_key"] != key || body["volume_mount_path"] != "/workspace/volume" {
		t.Errorf("volume fields: id=%v mount=%v key ok=%v", body["volume_id"], body["volume_mount_path"], body["volume_key"] == key)
	}
}

func TestPodsCreateWrongPassphraseSendsNothing(t *testing.T) {
	_, calls, _ := volumeAPI(t)
	cmd := newPodsCreateCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs([]string{"--image", "owner/image:tag", "--offer", "5", "--disk", "50", "--volume-id", "42", "--volume-passphrase-file", passphraseFile(t, "not the passphrase")})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "wrong passphrase") || strings.Contains(err.Error(), "not the passphrase") {
		t.Errorf("error: %v", err)
	}
	if len(*calls) != 0 {
		t.Errorf("a create request was sent with a wrong passphrase")
	}
}

func TestPodsStartWithAVolumePostsTheKey(t *testing.T) {
	key, calls, paths := volumeAPI(t)
	cmd := newPodLifecycleCmd("start")
	cmd.SetArgs([]string{"--kind", "cpu", "--pod", "p-1", "--volume-id", "42", "--volume-passphrase-file", passphraseFile(t, testVolumePassphrase)})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if len(*calls) != 1 || (*paths)[0] != "POST /update/api/startpod_cpu" {
		t.Fatalf("calls: %v", *paths)
	}
	body := (*calls)[0]
	if body["pod_uuid"] != "p-1" || body["volume_id"] != float64(42) || body["volume_key"] != key || len(body) != 3 {
		t.Errorf("body fields: %d, pod=%v", len(body), body["pod_uuid"])
	}
	// Without a volume the start is the GET it always was.
	plain := newPodLifecycleCmd("start")
	plain.SetArgs([]string{"--kind", "gpu", "--pod", "p-2"})
	if err := plain.Execute(); err != nil {
		t.Fatalf("plain start failed: %v", err)
	}
	if (*paths)[1] != "GET /update/api/startpod" {
		t.Errorf("plain start: %v", (*paths)[1])
	}
}

func TestBuildPodCreateRequestVolumeRules(t *testing.T) {
	if _, err := buildPodCreateRequest(podCreateOptions{Image: "ubuntu", OfferID: 1, DiskSize: "10", VolumeID: 7}); err == nil {
		t.Errorf("a volume without its key was accepted")
	}
	if _, err := buildPodCreateRequest(podCreateOptions{Image: "ubuntu", OfferID: 1, DiskSize: "10", VolumeMountPath: "/data"}); err == nil {
		t.Errorf("a mount path without a volume was accepted")
	}
	body, err := buildPodCreateRequest(podCreateOptions{Image: "ubuntu", OfferID: 1, DiskSize: "10", VolumeID: 7, VolumeKey: "k", VolumeMountPath: "/data"})
	if err != nil || body["volume_mount_path"] != "/data" || body["volume_key"] != "k" {
		t.Errorf("body: %v %v", body, err)
	}
}
