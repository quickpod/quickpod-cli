package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
	"quickpod-cli/internal/version"
)

var (
	configPath      string
	baseURLOverride string
	tokenOverride   string
	apiKeyOverride  string
	outputOverride  string
	profileOverride string

	// storedConfig is the config file as it is on disk; runtimeConfig is the
	// active profile with the environment and the flags applied.
	storedConfig  app.Config
	activeProfile string
	runtimeConfig app.Config
	apiClient     *app.Client

	// flagRoot is rootCmd, set in init: initRuntime reads its flags and cannot
	// name rootCmd itself (rootCmd refers to initRuntime).
	flagRoot *cobra.Command
)

var rootCmd = &cobra.Command{
	Use:   "quickpod",
	Short: "QuickPod GPU and CPU platform CLI",
	Long: `QuickPod is a Go CLI for the public and user-facing QuickPod GPU and CPU platform APIs.

It covers machine discovery, pods, templates, user account workflows, host machine listing,
user storage volumes, host store metadata, and user security operations.`,
	Example: `  quickpod auth login --api-key qpk_...
	quickpod search gpu --type A100 --max-hourly 2.5 --limit 10
	quickpod pods list --kind gpu
	quickpod templates list --scope my --kind gpu
	quickpod machines list --kind gpu
	quickpod storage volumes list
	quickpod account affiliations`,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if shouldSkipRuntimeInit(cmd) {
			return nil
		}
		return initRuntime()
	},
	SilenceUsage:  true,
	SilenceErrors: true,
}

func Execute() error {
	return rootCmd.Execute()
}

func init() {
	defaultConfigPath, err := app.DefaultConfigPath()
	if err != nil {
		defaultConfigPath = "./quickpod-cli-config.json"
	}

	rootCmd.PersistentFlags().StringVar(&configPath, "config", defaultConfigPath, "config file path")
	rootCmd.PersistentFlags().StringVar(&baseURLOverride, "base-url", "", "override the QuickPod API base URL")
	rootCmd.PersistentFlags().StringVar(&tokenOverride, "token", "", "override the stored auth token or API key for this invocation")
	rootCmd.PersistentFlags().StringVar(&apiKeyOverride, "api-key", "", "secure API key (qpk_...) for this invocation; with 'auth login' it is the key to validate and store")
	rootCmd.PersistentFlags().StringVarP(&outputOverride, "output", "o", "", "output format: table or json")
	rootCmd.PersistentFlags().StringVar(&profileOverride, "profile", "", "named credential to use (see 'quickpod profiles'); also QUICKPOD_PROFILE")

	addCommands(rootCmd)
	flagRoot = rootCmd
	if app.BrowserBuild {
		applyBrowserBuild(rootCmd)
	}
}

// addCommands puts every command group under root.
func addCommands(root *cobra.Command) {
	root.AddCommand(newAuthCmd())
	root.AddCommand(newProfilesCmd())
	root.AddCommand(newUpCmd())
	root.AddCommand(newMCPCmd())
	root.AddCommand(newSearchCmd())
	root.AddCommand(newCatalogCmd())
	root.AddCommand(newPodsCmd())
	root.AddCommand(newClustersCmd())
	root.AddCommand(newServerlessCmd())
	root.AddCommand(newTemplatesCmd())
	root.AddCommand(newMachinesCmd())
	root.AddCommand(newStorageCmd())
	root.AddCommand(newAccountCmd())
	root.AddCommand(newSecurityCmd())
	root.AddCommand(newStoreCmd())
	root.AddCommand(newCompletionCmd())
	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the CLI version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			verbose, _ := cmd.Flags().GetBool("verbose")
			if verbose {
				fmt.Fprintln(os.Stdout, version.Multiline())
				return
			}
			fmt.Fprintln(os.Stdout, "quickpod-cli "+version.String())
		},
	})
	root.Commands()[len(root.Commands())-1].Flags().Bool("verbose", false, "print version, commit, and build metadata")
}

func shouldSkipRuntimeInit(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	switch cmd.Name() {
	case "version", "completion":
		return true
	case "serve":
		// 'mcp serve' takes each caller's key from the request; it reads no
		// stored credential.
		return cmd.Parent() != nil && cmd.Parent().Name() == "mcp"
	default:
		return false
	}
}

func initRuntime() error {
	// The console build has no config file: its credential is the console
	// session, handed over by the page in QUICKPOD_TOKEN.
	config := app.DefaultConfig()
	if app.BrowserBuild {
		if name := firstChangedFlag(flagRoot, browserRefusedFlags); name != "" {
			return browserFlagError(name)
		}
	} else {
		loaded, err := app.LoadConfig(configPath)
		if err != nil {
			return err
		}
		config = loaded
	}
	storedConfig = config
	activeProfile = firstNonEmpty(profileOverride, os.Getenv("QUICKPOD_PROFILE"), config.CurrentProfile, app.DefaultProfile)
	if !app.ValidProfileName(activeProfile) {
		return fmt.Errorf("invalid profile name %q: use letters, digits, '-', '_' or '.'", activeProfile)
	}
	if activeProfile != app.DefaultProfile {
		// A profile that does not exist yet is empty: 'auth login --profile NAME' creates it.
		profile := config.Profiles[activeProfile]
		config.Token = profile.Token
		config.BaseURL = firstNonEmpty(profile.BaseURL, app.DefaultBaseURL)
	}

	if envBaseURL := strings.TrimSpace(os.Getenv("QUICKPOD_BASE_URL")); envBaseURL != "" {
		config.BaseURL = envBaseURL
	}
	if envToken := strings.TrimSpace(os.Getenv("QUICKPOD_TOKEN")); envToken != "" {
		config.Token = envToken
	}
	if envAPIKey := strings.TrimSpace(os.Getenv("QUICKPOD_API_KEY")); envAPIKey != "" {
		config.Token = envAPIKey
	}
	if envOutput := strings.TrimSpace(os.Getenv("QUICKPOD_OUTPUT")); envOutput != "" {
		config.Output = envOutput
	}

	if strings.TrimSpace(baseURLOverride) != "" {
		config.BaseURL = baseURLOverride
	}
	if strings.TrimSpace(tokenOverride) != "" {
		config.Token = tokenOverride
	}
	if strings.TrimSpace(apiKeyOverride) != "" {
		config.Token = apiKeyOverride
	}
	if strings.TrimSpace(outputOverride) != "" {
		config.Output = outputOverride
	}

	normalizedBaseURL, err := app.NormalizeBaseURL(config.BaseURL)
	if err != nil {
		return err
	}
	config.BaseURL = normalizedBaseURL
	config.Output = strings.ToLower(strings.TrimSpace(config.Output))
	if config.Output == "" {
		config.Output = "table"
	}
	if config.Output != "table" && config.Output != "json" {
		return fmt.Errorf("unsupported output format %q", config.Output)
	}

	runtimeConfig = config
	apiClient = app.NewClient(runtimeConfig.BaseURL, runtimeConfig.Token)
	return nil
}

// saveRuntimeConfig stores the active profile's credential and address (and
// the output format) and leaves the other profiles as they are.
func saveRuntimeConfig() error {
	out := storedConfig
	out.Output = runtimeConfig.Output
	if activeProfile == "" || activeProfile == app.DefaultProfile {
		out.BaseURL, out.Token = runtimeConfig.BaseURL, runtimeConfig.Token
	} else {
		if out.Profiles == nil {
			out.Profiles = map[string]app.Profile{}
		}
		out.Profiles[activeProfile] = app.Profile{BaseURL: runtimeConfig.BaseURL, Token: runtimeConfig.Token}
	}
	if err := app.SaveConfig(configPath, out); err != nil {
		return err
	}
	storedConfig = out
	return nil
}

func newCompletionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "completion [bash|zsh|fish|powershell]",
		Short: "Generate shell completion",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch args[0] {
			case "bash":
				return rootCmd.GenBashCompletion(os.Stdout)
			case "zsh":
				return rootCmd.GenZshCompletion(os.Stdout)
			case "fish":
				return rootCmd.GenFishCompletion(os.Stdout, true)
			case "powershell":
				return rootCmd.GenPowerShellCompletionWithDesc(os.Stdout)
			default:
				return fmt.Errorf("unsupported shell %q", args[0])
			}
		},
	}
	return cmd
}
