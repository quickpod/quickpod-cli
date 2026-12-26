package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// The console build (GOOS=js GOARCH=wasm) is this CLI as a WebAssembly module
// inside console.quickpod.io. It works with the session of the account that is
// signed in there: the page hands the session over in QUICKPOD_TOKEN and its
// API address in QUICKPOD_BASE_URL, for one command at a time. It has no files,
// no keyboard prompt and nothing to store, so what needs those is left out.

// browserRemovedCommands are the commands the console build does not have:
//   - signing in, stored credentials and profiles (the session is the page's;
//     `auth token` would print it),
//   - the MCP server and shell completion scripts (nothing to serve or install),
//   - changes to two-factor authentication (they stay on the Settings page).
var browserRemovedCommands = [][]string{
	{"auth", "login"},
	{"auth", "google"},
	{"auth", "github"},
	{"auth", "signup"},
	{"auth", "logout"},
	{"auth", "token"},
	{"auth", "set-token"},
	{"profiles"},
	{"mcp"},
	{"completion"},
	{"security", "enable-email-2fa"},
	{"security", "setup-totp"},
	{"security", "enable-totp"},
	{"security", "disable-2fa"},
}

// browserRefusedFlags would point a command at another credential or another
// address. The console build refuses them, so a pasted command line can never
// send the console session anywhere but the console's own API.
var browserRefusedFlags = []string{"config", "base-url", "token", "api-key", "profile"}

const browserExample = `  quickpod auth me
  quickpod search gpu --type A100 --max-hourly 2.5 --limit 10
  quickpod pods list --kind gpu
  quickpod templates list --scope my --kind gpu
  quickpod machines list --kind gpu
  quickpod storage volumes list`

// applyBrowserBuild takes out of root what the console build cannot offer.
func applyBrowserBuild(root *cobra.Command) {
	for _, path := range browserRemovedCommands {
		if command := subCommand(root, path); command != nil && command.Parent() != nil {
			command.Parent().RemoveCommand(command)
		}
	}
	for _, name := range browserRefusedFlags {
		if flag := root.PersistentFlags().Lookup(name); flag != nil {
			flag.Hidden = true
		}
	}
	// Without this, cobra puts its own `completion` command where ours was.
	root.CompletionOptions.DisableDefaultCmd = true
	root.Example = browserExample
}

// subCommand follows path down from root by command names; nil when a step is missing.
func subCommand(root *cobra.Command, path []string) *cobra.Command {
	current := root
	for _, name := range path {
		var next *cobra.Command
		for _, child := range current.Commands() {
			if child.Name() == name {
				next = child
				break
			}
		}
		if next == nil {
			return nil
		}
		current = next
	}
	if current == root {
		return nil
	}
	return current
}

// firstChangedFlag names the first of names that was given on the command line.
func firstChangedFlag(root *cobra.Command, names []string) string {
	if root == nil {
		return ""
	}
	for _, name := range names {
		if flag := root.PersistentFlags().Lookup(name); flag != nil && flag.Changed {
			return name
		}
	}
	return ""
}

func browserFlagError(name string) error {
	return fmt.Errorf("--%s is not available in the console terminal: it works with the account signed in to the console", name)
}
