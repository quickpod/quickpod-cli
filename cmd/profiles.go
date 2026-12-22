package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
)

// Named profiles: more than one credential in one config file, such as a
// personal key, a team key and an agent key.
//
//	quickpod auth login --profile agent --api-key qpk_...
//	quickpod --profile agent pods list
//	quickpod profiles use agent
func newProfilesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profiles",
		Short: "Manage named credentials (--profile NAME)",
		Long: "A profile is a stored credential with its API address. Every command takes --profile NAME\n" +
			"(or QUICKPOD_PROFILE); 'auth login --profile NAME' creates one. The credential stored without\n" +
			"a name is the profile \"default\".",
		Example: "  quickpod auth login --profile agent --api-key qpk_...\n  quickpod profiles list\n  quickpod profiles use agent\n  quickpod --profile default pods list",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the stored profiles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			current := firstNonEmpty(storedConfig.CurrentProfile, app.DefaultProfile)
			type row struct {
				Name       string `json:"name"`
				Current    bool   `json:"current"`
				BaseURL    string `json:"base_url"`
				Credential string `json:"credential"`
			}
			rows := []row{}
			table := [][]string{}
			for _, name := range storedConfig.ProfileNames() {
				baseURL, token := storedConfig.BaseURL, storedConfig.Token
				if name != app.DefaultProfile {
					baseURL, token = firstNonEmpty(storedConfig.Profiles[name].BaseURL, app.DefaultBaseURL), storedConfig.Profiles[name].Token
				}
				r := row{Name: name, Current: name == current, BaseURL: baseURL, Credential: credentialKind(token)}
				rows = append(rows, r)
				table = append(table, []string{r.Name, boolString(r.Current), r.BaseURL, r.Credential})
			}
			return renderTableOrJSON(rows, []string{"PROFILE", "CURRENT", "API", "CREDENTIAL"}, table)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "use NAME",
		Short: "Make a profile the one used without --profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name != app.DefaultProfile {
				if _, ok := storedConfig.Profiles[name]; !ok {
					return fmt.Errorf("no profile %q; create it with 'quickpod auth login --profile %s'", name, name)
				}
			}
			out := storedConfig
			out.CurrentProfile = name
			if name == app.DefaultProfile {
				out.CurrentProfile = ""
			}
			if err := app.SaveConfig(configPath, out); err != nil {
				return err
			}
			storedConfig = out
			result := map[string]string{"current_profile": name}
			return renderTableOrJSON(result, []string{"KEY", "VALUE"}, [][]string{{"current_profile", name}})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "remove NAME",
		Short: "Delete a stored profile and its credential",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == app.DefaultProfile {
				return fmt.Errorf("the default profile is removed with 'quickpod auth logout'")
			}
			if _, ok := storedConfig.Profiles[name]; !ok {
				return fmt.Errorf("no profile %q", name)
			}
			out := storedConfig
			out.Profiles = make(map[string]app.Profile, len(storedConfig.Profiles))
			for key, value := range storedConfig.Profiles {
				if key != name {
					out.Profiles[key] = value
				}
			}
			if out.CurrentProfile == name {
				out.CurrentProfile = ""
			}
			if err := app.SaveConfig(configPath, out); err != nil {
				return err
			}
			storedConfig = out
			result := map[string]string{"removed": name}
			return renderTableOrJSON(result, []string{"KEY", "VALUE"}, [][]string{{"removed", name}})
		},
	})
	return cmd
}

// credentialKind names a stored credential without showing it.
func credentialKind(token string) string {
	switch {
	case strings.TrimSpace(token) == "":
		return "none"
	case app.IsAPIKeyCredential(token):
		return "API key"
	default:
		return "session token"
	}
}
