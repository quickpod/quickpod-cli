package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func browserTestRoot() *cobra.Command {
	root := &cobra.Command{Use: "quickpod"}
	for _, name := range []string{"config", "base-url", "token", "api-key", "profile", "output"} {
		root.PersistentFlags().String(name, "", "")
	}
	addCommands(root)
	return root
}

func TestApplyBrowserBuildRemovesCommands(t *testing.T) {
	root := browserTestRoot()
	for _, path := range browserRemovedCommands {
		if subCommand(root, path) == nil {
			t.Fatalf("command %q does not exist: the list of removed commands is stale", strings.Join(path, " "))
		}
	}
	applyBrowserBuild(root)
	for _, path := range browserRemovedCommands {
		if subCommand(root, path) != nil {
			t.Errorf("command %q is still there", strings.Join(path, " "))
		}
	}
	for _, path := range [][]string{
		{"auth", "me"}, {"security", "2fa-status"}, {"search", "gpu"}, {"pods", "list"}, {"pods", "create"},
		{"pods", "access", "show"}, {"pods", "ssh-key"}, {"clusters"}, {"serverless"}, {"templates"},
		{"machines"}, {"storage"}, {"account"}, {"store"}, {"catalog"}, {"up"},
	} {
		if subCommand(root, path) == nil {
			t.Errorf("command %q is gone", strings.Join(path, " "))
		}
	}
}

func TestApplyBrowserBuildHidesCredentialFlags(t *testing.T) {
	root := browserTestRoot()
	applyBrowserBuild(root)
	for _, name := range browserRefusedFlags {
		flag := root.PersistentFlags().Lookup(name)
		if flag == nil || !flag.Hidden {
			t.Errorf("--%s is not hidden", name)
		}
	}
	if flag := root.PersistentFlags().Lookup("output"); flag == nil || flag.Hidden {
		t.Errorf("--output must stay visible")
	}
	if strings.Contains(root.Example, "auth login") {
		t.Errorf("the examples still name auth login")
	}
}

func TestFirstChangedFlag(t *testing.T) {
	root := browserTestRoot()
	if got := firstChangedFlag(root, browserRefusedFlags); got != "" {
		t.Fatalf("no flag given, got %q", got)
	}
	if err := root.PersistentFlags().Set("base-url", "https://elsewhere.example"); err != nil {
		t.Fatal(err)
	}
	if got := firstChangedFlag(root, browserRefusedFlags); got != "base-url" {
		t.Fatalf("want base-url, got %q", got)
	}
	if message := browserFlagError("base-url").Error(); !strings.Contains(message, "--base-url") {
		t.Fatalf("message does not name the flag: %s", message)
	}
}
