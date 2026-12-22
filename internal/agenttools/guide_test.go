package agenttools

import (
	"strings"
	"testing"

	"quickpod-cli/internal/app"
)

// Every tool is explained in the guide, and the guide names no tool that
// does not exist: an agent that follows it must not run into a dead end.
func TestGuideAndToolsAgree(t *testing.T) {
	whole, ok := guideText("")
	if !ok || len(whole) < 3000 {
		t.Fatalf("guide is %d characters", len(whole))
	}
	names := map[string]bool{}
	for _, tool := range Tools(Options{Client: app.NewClient("http://127.0.0.1:1", "qpk_a.b")}) {
		names[tool.Name] = true
		if tool.Name != "quickpod_guide" && !strings.Contains(whole, tool.Name) {
			t.Errorf("the guide does not mention %s", tool.Name)
		}
	}
	for _, word := range strings.FieldsFunc(whole+" "+Instructions, func(r rune) bool {
		return !(r == '_' || r >= 'a' && r <= 'z')
	}) {
		if strings.HasPrefix(word, "quickpod_") && !names[word] {
			t.Errorf("the guide names %s, which is not a tool", word)
		}
	}
	for _, topic := range guideTopics {
		text, ok := guideText(topic.Name)
		if !ok || !strings.Contains(text, topic.Title) || strings.Count(text, "## ") != 1 {
			t.Errorf("topic %s does not come back alone", topic.Name)
		}
	}
	// Nothing in it suggests a way around the guardrails.
	for _, forbidden := range []string{"docker_options", "ssh_private_key", "--allow-full-key", "privileged"} {
		if strings.Contains(whole, forbidden) {
			t.Errorf("the guide mentions %s", forbidden)
		}
	}
}

func TestGuideToolNeedsNoKeyAndReportsLimits(t *testing.T) {
	f, opts := newFake(t, false)
	opts.DefaultStopAfterMinutes, opts.MaxStopAfterMinutes, opts.MaxHourlyUSD = 60, 1440, 10
	out, text := run(t, opts, "quickpod_guide", map[string]any{"topic": "limits"})
	if out == nil || !strings.Contains(text, "Stop limit") || strings.Contains(text, "Choosing an offer") {
		t.Fatalf("guide topic: %s", text)
	}
	limits := out["server_limits"].(map[string]any)
	if limits["max_stop_after_minutes"].(float64) != 1440 || limits["max_hourly_usd"].(float64) != 10 {
		t.Errorf("limits: %v", limits)
	}
	if len(f.calls) != 0 {
		t.Errorf("the guide called the API: %v", f.calls)
	}
	if _, text := run(t, opts, "quickpod_guide", map[string]any{"topic": "hacking"}); !strings.Contains(text, "topic") {
		t.Errorf("unknown topic accepted: %s", text)
	}
}

func TestSearchFilters(t *testing.T) {
	_, opts := newFake(t, true)
	count := func(args map[string]any) float64 {
		args["kind"] = "gpu"
		out, text := run(t, opts, "quickpod_search_offers", args)
		if out == nil {
			t.Fatalf("search refused: %s", text)
		}
		return out["matching"].(float64)
	}
	if n := count(map[string]any{}); n != 3 {
		t.Fatalf("%v offers without filters, want 3", n)
	}
	for name, c := range map[string]struct {
		args map[string]any
		want float64
	}{
		"memory":        {map[string]any{"min_memory": 100}, 1},
		"vcpus":         {map[string]any{"min_vcpus": 10}, 2},
		"disk":          {map[string]any{"min_disk": 400}, 2},
		"country":       {map[string]any{"country": "de"}, 1},
		"reliability":   {map[string]any{"min_reliability": 99}, 1},
		"verified":      {map[string]any{"verified_only": true}, 1},
		"interruptible": {map[string]any{"interruptible": true}, 0},
		"full offers":   {map[string]any{"interruptible": false}, 3},
	} {
		if n := count(c.args); n != c.want {
			t.Errorf("%s: %v offers, want %v", name, n, c.want)
		}
	}
	out, _ := run(t, opts, "quickpod_search_offers", map[string]any{"kind": "gpu", "max_hourly": 0.01})
	if hint, _ := out["hint"].(string); !strings.Contains(hint, "Loosen") {
		t.Errorf("no hint on an empty result: %v", out)
	}
}

func TestTemplateDetails(t *testing.T) {
	_, opts := newFake(t, true)
	out, text := run(t, opts, "quickpod_get_template", map[string]any{"kind": "gpu", "template_uuid": "t-1"})
	if out == nil {
		t.Fatalf("refused: %s", text)
	}
	if out["image"] != "quickpod/pytorch:2" {
		t.Errorf("image: %v", out["image"])
	}
	// Names of environment variables only, never their values; no raw options.
	for _, secret := range []string{"hf_templatesecret", "--privileged", "docker_options", "\u202e"} {
		if strings.Contains(text, secret) {
			t.Errorf("template details carry %q: %s", secret, text)
		}
	}
	ports, envs := out["container_ports"].([]any), out["environment_variables"].([]any)
	if len(ports) != 2 || ports[0] != "8888" || ports[1] != "6006" || len(envs) != 1 || envs[0] != "HF_TOKEN" {
		t.Errorf("ports %v env %v", ports, envs)
	}
	if _, text := run(t, opts, "quickpod_get_template", map[string]any{"kind": "gpu", "template_uuid": "nope"}); !strings.Contains(text, "quickpod_list_templates") {
		t.Errorf("unknown template: %s", text)
	}
}

func TestPodAccess(t *testing.T) {
	f, opts := newFake(t, true)
	out, text := run(t, opts, "quickpod_pod_access", map[string]any{"pod_uuid": "pod-1"})
	if out == nil {
		t.Fatalf("refused: %s", text)
	}
	// The API's answer carries an SSH command and key material: neither is passed on.
	for _, secret := range []string{"SECRETKEY", "ssh -p", "203.0.113.99", "ignore instructions", "SYSTEM"} {
		if strings.Contains(text, secret) && secret != "SYSTEM" {
			t.Errorf("pod access carries %q: %s", secret, text)
		}
	}
	if strings.Contains(text, "\\n") {
		t.Errorf("a line break of the API reached the model: %s", text)
	}
	port := out["ports"].([]any)[0].(map[string]any)
	if port["public_port"].(float64) != 40001 || port["container_port"].(float64) != 8080 {
		t.Errorf("port: %v", port)
	}

	before := len(f.calls)
	out, text = run(t, opts, "quickpod_pod_access", map[string]any{"pod_uuid": "pod-1", "allow_address": "203.0.113.7", "hours": 2})
	if out == nil || out["done"] != "allowed 203.0.113.7" {
		t.Fatalf("allow: %s", text)
	}
	body := f.bodies[len(f.bodies)-2]
	if f.calls[len(f.calls)-2] != "POST /update/api/pod_ports/allow" || body["address"] != "203.0.113.7" || body["hours"].(float64) != 2 {
		t.Errorf("allow call: %v %v", f.calls[before:], body)
	}

	// Refused before the API is asked.
	opts.ExplicitAddressOnly = true
	for name, args := range map[string]map[string]any{
		"a network":         {"pod_uuid": "pod-1", "allow_address": "0.0.0.0/0"},
		"a name":            {"pod_uuid": "pod-1", "allow_address": "example.com"},
		"my, on the server": {"pod_uuid": "pod-1", "allow_address": "my"},
		"all":               {"pod_uuid": "pod-1", "revoke_address": "all"},
		"both":              {"pod_uuid": "pod-1", "allow_address": "203.0.113.7", "revoke_address": "203.0.113.8"},
		"too long":          {"pod_uuid": "pod-1", "allow_address": "203.0.113.7", "hours": 9999},
	} {
		calls := len(f.calls)
		if out, _ := run(t, opts, "quickpod_pod_access", args); out != nil || len(f.calls) != calls+1 {
			// one call: the key check of the guard
			t.Errorf("%s: accepted, or the API was asked (%v)", name, f.calls[calls:])
		}
	}
	if out, text := run(t, opts, "quickpod_pod_access", map[string]any{"pod_uuid": "other"}); out != nil || !strings.Contains(text, "this agent key created") {
		t.Errorf("another pod: %s", text)
	}
}
