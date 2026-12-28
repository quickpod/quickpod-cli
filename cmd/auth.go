package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"quickpod-cli/internal/app"
)

type oauthExchangeResponse struct {
	AuthToken         string `json:"authToken"`
	Result            string `json:"result"`
	ID                int64  `json:"id"`
	Provider          string `json:"provider"`
	IsNewUser         bool   `json:"is_new_user"`
	SignupRequired    bool   `json:"signup_required"`
	SignupToken       string `json:"signup_token"`
	Email             string `json:"email"`
	Name              string `json:"name"`
	EmailVerified     bool   `json:"email_verified"`
	AvatarURL         string `json:"avatar_url"`
	TwoFactorRequired bool   `json:"two_factor_required"`
	TwoFactorMethod   string `json:"two_factor_method"`
	Message           string `json:"message"`
	Error             string `json:"error"`
}

func newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Authenticate and manage the local QuickPod session",
	}

	cmd.AddCommand(newAuthLoginCmd())
	cmd.AddCommand(newAuthOAuthLoginCmd("google"))
	cmd.AddCommand(newAuthOAuthLoginCmd("github"))
	cmd.AddCommand(newAuthSignupCmd())
	cmd.AddCommand(newAuthMeCmd())
	cmd.AddCommand(newAuthLogoutCmd())
	cmd.AddCommand(newAuthTokenCmd())
	cmd.AddCommand(newAuthSetTokenCmd())

	return cmd
}

func newAuthOAuthLoginCmd(provider string) *cobra.Command {
	var code string
	var redirectURI string
	var userType string
	var affiliatedWith string
	var twoFactorCode string
	var clientID string
	var printAuthURL bool

	cmd := &cobra.Command{
		Use:   provider,
		Short: fmt.Sprintf("Log in with %s OAuth", strings.Title(provider)),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()

			if printAuthURL {
				authURL, err := buildOAuthAuthorizationURL(provider, clientID, redirectURI)
				if err != nil {
					return err
				}
				if runtimeConfig.Output == "json" {
					return app.PrintJSON(map[string]string{"provider": provider, "authorization_url": authURL})
				}
				fmt.Fprintln(os.Stdout, authURL)
				return nil
			}

			if strings.TrimSpace(code) == "" {
				return fmt.Errorf("--code is required; use --print-auth-url if you need the provider authorization URL")
			}
			if strings.TrimSpace(redirectURI) == "" {
				return fmt.Errorf("--redirect-uri is required")
			}

			response, err := performOAuthLogin(ctx, provider, code, redirectURI, userType, affiliatedWith, twoFactorCode)
			if err != nil {
				return err
			}

			runtimeConfig.Token = response.AuthToken
			if err := saveRuntimeConfig(); err != nil {
				return err
			}
			apiClient.SetToken(response.AuthToken)

			rows := [][]string{
				{"status", firstNonEmpty(response.Result, "OAuth login successful")},
				{"provider", firstNonEmpty(response.Provider, provider)},
				{"id", fmt.Sprintf("%d", response.ID)},
				{"is_new_user", boolString(response.IsNewUser)},
			}
			if strings.TrimSpace(response.TwoFactorMethod) != "" {
				rows = append(rows, []string{"2fa", response.TwoFactorMethod})
			}

			return renderTableOrJSON(map[string]any{
				"status":      firstNonEmpty(response.Result, "OAuth login successful"),
				"provider":    firstNonEmpty(response.Provider, provider),
				"id":          response.ID,
				"is_new_user": response.IsNewUser,
				"2fa":         firstNonEmpty(response.TwoFactorMethod, "none"),
			}, []string{"KEY", "VALUE"}, rows)
		},
	}

	cmd.Flags().StringVar(&code, "code", "", "OAuth authorization code returned by the provider")
	cmd.Flags().StringVar(&redirectURI, "redirect-uri", "", "redirect URI used in the OAuth authorization request")
	cmd.Flags().StringVar(&userType, "user-type", "", "required for first-time OAuth signup: user or host")
	cmd.Flags().StringVar(&affiliatedWith, "affiliated-with", "", "optional affiliation code for first-time OAuth signup")
	cmd.Flags().StringVar(&twoFactorCode, "two-factor-code", "", "two-factor code for email, TOTP or SMS login")
	cmd.Flags().StringVar(&clientID, "client-id", "", "OAuth client ID used only for --print-auth-url")
	cmd.Flags().BoolVar(&printAuthURL, "print-auth-url", false, "print the provider authorization URL instead of exchanging a code")
	return cmd
}

const (
	consoleURL        = "https://console.quickpod.io"
	consoleAPIKeysURL = consoleURL + "/settings?tab=keys"
)

// apiKeyHelp tells users where to create the API key the CLI signs in with.
var apiKeyHelp = "Create an API key in the QuickPod console under Settings > Keys > Secure API Keys > Create API key (" +
	consoleAPIKeysURL + "). The key starts with qpk_ and is shown only once."

type apiKeyLoginResult struct {
	Profile      map[string]any
	ScopeLimited bool
}

func newAuthLoginCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in with a QuickPod API key",
		Long: `Sign in with a QuickPod API key and store it in the CLI config file (mode 0600).

The key is taken from --api-key, else from the QUICKPOD_API_KEY environment
variable, else you are prompted for it (hidden input). It is checked against
the API before it is saved.

Password login is no longer supported: console logins need a browser
verification challenge, so the CLI signs in with an API key instead.
` + apiKeyHelp,
		Example: "  quickpod auth login\n  quickpod auth login --api-key qpk_...\n  QUICKPOD_API_KEY=qpk_... quickpod auth login",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			key, err := resolveLoginAPIKey()
			if err != nil {
				return err
			}

			result, err := loginWithAPIKey(ctx, key)
			if err != nil {
				return err
			}

			data := map[string]any{
				"status":     "logged in",
				"credential": "api_key",
				"key_prefix": apiKeyDisplayPrefix(key),
				"base_url":   runtimeConfig.BaseURL,
				"config":     configPath,
			}
			rows := [][]string{
				{"status", "logged in"},
				{"credential", "API key"},
				{"key_prefix", apiKeyDisplayPrefix(key)},
				{"base_url", runtimeConfig.BaseURL},
				{"config", configPath},
			}
			for _, field := range []string{"id", "name", "email"} {
				if value := app.StringValue(result.Profile[field]); value != "" {
					data[field] = result.Profile[field]
					rows = append(rows, []string{field, value})
				}
			}
			if result.ScopeLimited {
				note := "key accepted, but it lacks the profile:read scope; commands outside its scopes will be refused"
				data["note"] = note
				rows = append(rows, []string{"note", note})
			}
			return renderTableOrJSON(data, []string{"KEY", "VALUE"}, rows)
		},
	}
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		message := err.Error()
		for _, removed := range []string{"--email", "--password", "--two-factor-code"} {
			if strings.Contains(message, removed) {
				return fmt.Errorf("%v: password login was removed; the CLI now signs in with an API key ('quickpod auth login --api-key qpk_...'). %s", err, apiKeyHelp)
			}
		}
		return err
	})
	return cmd
}

// resolveLoginAPIKey returns the API key from --api-key, QUICKPOD_API_KEY or a hidden prompt.
func resolveLoginAPIKey() (string, error) {
	if key := strings.TrimSpace(apiKeyOverride); key != "" {
		return key, nil
	}
	if key := strings.TrimSpace(os.Getenv("QUICKPOD_API_KEY")); key != "" {
		return key, nil
	}
	fmt.Fprintln(os.Stderr, apiKeyHelp)
	key, err := promptSecret("API key: ")
	if err != nil {
		return "", fmt.Errorf("could not read the API key: %w", err)
	}
	if key == "" {
		return "", fmt.Errorf("an API key is required. %s", apiKeyHelp)
	}
	return key, nil
}

// loginWithAPIKey validates key against GET /update/auth/me (sent as X-API-Key)
// and, when the API accepts it, stores it as the CLI credential.
func loginWithAPIKey(ctx context.Context, key string) (*apiKeyLoginResult, error) {
	key = strings.TrimSpace(key)
	if !app.IsAPIKeyCredential(key) || len(key) <= len("qpk_") {
		return nil, fmt.Errorf("this does not look like a QuickPod API key (it should start with qpk_). %s", apiKeyHelp)
	}

	result := &apiKeyLoginResult{}
	client := app.NewClient(runtimeConfig.BaseURL, key)
	if err := client.Get(ctx, "/update/auth/me", nil, true, &result.Profile); err != nil {
		var apiErr *app.APIError
		switch {
		case errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized:
			return nil, fmt.Errorf("the API rejected this API key (unknown, revoked or expired); nothing was saved. %s", apiKeyHelp)
		case errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusForbidden && strings.Contains(strings.ToLower(apiErr.Message), "scope"):
			// The key authenticated but may not read the profile; it is still valid.
			result.ScopeLimited = true
			result.Profile = nil
		default:
			return nil, fmt.Errorf("could not validate the API key; nothing was saved: %w", err)
		}
	}

	runtimeConfig.Token = key
	if err := saveRuntimeConfig(); err != nil {
		return nil, err
	}
	if apiClient != nil {
		apiClient.SetToken(key)
	}
	return result, nil
}

// apiKeyDisplayPrefix returns the public part of a key (qpk_<prefix>), never the secret.
func apiKeyDisplayPrefix(key string) string {
	if index := strings.Index(key, "."); index > 0 {
		return key[:index]
	}
	if len(key) > 8 {
		return key[:8] + "..."
	}
	return "qpk_..."
}

func performOAuthLogin(ctx context.Context, provider string, code string, redirectURI string, userType string, affiliatedWith string, twoFactorCode string) (*oauthExchangeResponse, error) {
	response, err := sendOAuthExchangeRequest(ctx, provider, map[string]any{
		"code":            strings.TrimSpace(code),
		"redirect_uri":    strings.TrimSpace(redirectURI),
		"user_type":       strings.TrimSpace(userType),
		"affiliatedwith":  strings.TrimSpace(affiliatedWith),
		"two_factor_code": strings.TrimSpace(twoFactorCode),
	})
	if err != nil {
		return nil, err
	}

	if response.SignupRequired {
		chosenType := strings.TrimSpace(userType)
		if chosenType == "" {
			fmt.Fprintf(os.Stdout, "OAuth signup required for %s (%s)\n", firstNonEmpty(response.Email, response.Name), provider)
			promptedType, promptErr := promptLine("Account type [user/host]: ")
			if promptErr != nil {
				return nil, promptErr
			}
			chosenType = promptedType
		}
		chosenType = strings.ToLower(strings.TrimSpace(chosenType))
		if chosenType != "user" && chosenType != "host" {
			return nil, fmt.Errorf("invalid user type %q; use user or host", chosenType)
		}

		response, err = sendOAuthExchangeRequest(ctx, provider, map[string]any{
			"signup_token":    response.SignupToken,
			"user_type":       chosenType,
			"affiliatedwith":  strings.TrimSpace(affiliatedWith),
			"two_factor_code": strings.TrimSpace(twoFactorCode),
		})
		if err != nil {
			return nil, err
		}
		userType = chosenType
	}

	if strings.TrimSpace(response.AuthToken) != "" {
		return response, nil
	}

	if response.TwoFactorRequired {
		method := firstNonEmpty(response.TwoFactorMethod, "unknown")
		message := firstNonEmpty(response.Message, "Two-factor verification is required")
		if strings.TrimSpace(twoFactorCode) != "" {
			return nil, fmt.Errorf("two-factor login challenge for %s was not completed: %s", method, message)
		}
		fmt.Fprintf(os.Stdout, "%s (%s)\n", message, method)
		codePrompt, promptErr := promptSecret("Two-factor code: ")
		if promptErr != nil {
			return nil, promptErr
		}
		if strings.TrimSpace(codePrompt) == "" {
			return nil, fmt.Errorf("two-factor code is required to complete oauth login")
		}

		payload := map[string]any{
			"code":            strings.TrimSpace(code),
			"redirect_uri":    strings.TrimSpace(redirectURI),
			"user_type":       strings.TrimSpace(userType),
			"affiliatedwith":  strings.TrimSpace(affiliatedWith),
			"two_factor_code": strings.TrimSpace(codePrompt),
		}
		if strings.TrimSpace(response.SignupToken) != "" {
			payload = map[string]any{
				"signup_token":    strings.TrimSpace(response.SignupToken),
				"user_type":       strings.TrimSpace(firstNonEmpty(userType, "user")),
				"affiliatedwith":  strings.TrimSpace(affiliatedWith),
				"two_factor_code": strings.TrimSpace(codePrompt),
			}
		}

		response, err = sendOAuthExchangeRequest(ctx, provider, payload)
		if err != nil {
			return nil, err
		}
		response.TwoFactorMethod = method
	}

	if strings.TrimSpace(response.AuthToken) == "" {
		if response.Error != "" {
			return nil, fmt.Errorf(response.Error)
		}
		if response.Message != "" {
			return nil, fmt.Errorf(response.Message)
		}
		return nil, fmt.Errorf("oauth login did not return an auth token")
	}

	return response, nil
}

func sendOAuthExchangeRequest(ctx context.Context, provider string, payload map[string]any) (*oauthExchangeResponse, error) {
	endpoint := "/update/auth/oauth/" + provider + "/exchange"
	var response oauthExchangeResponse
	if err := postJSON(ctx, endpoint, payload, false, &response); err != nil {
		return nil, err
	}
	return &response, nil
}

func buildOAuthAuthorizationURL(provider string, clientID string, redirectURI string) (string, error) {
	resolvedClientID := strings.TrimSpace(clientID)
	if resolvedClientID == "" {
		switch provider {
		case "google":
			resolvedClientID = strings.TrimSpace(os.Getenv("QUICKPOD_GOOGLE_CLIENT_ID"))
		case "github":
			resolvedClientID = strings.TrimSpace(os.Getenv("QUICKPOD_GITHUB_CLIENT_ID"))
		}
	}
	if resolvedClientID == "" {
		return "", fmt.Errorf("client ID is required for %s auth URL generation; pass --client-id or set the matching QUICKPOD_*_CLIENT_ID env var", provider)
	}
	if strings.TrimSpace(redirectURI) == "" {
		return "", fmt.Errorf("--redirect-uri is required")
	}

	switch provider {
	case "google":
		query := url.Values{}
		query.Set("client_id", resolvedClientID)
		query.Set("redirect_uri", redirectURI)
		query.Set("response_type", "code")
		query.Set("scope", "openid email profile")
		query.Set("access_type", "offline")
		query.Set("prompt", "consent")
		return "https://accounts.google.com/o/oauth2/v2/auth?" + query.Encode(), nil
	case "github":
		query := url.Values{}
		query.Set("client_id", resolvedClientID)
		query.Set("redirect_uri", redirectURI)
		query.Set("scope", "read:user user:email")
		return "https://github.com/login/oauth/authorize?" + query.Encode(), nil
	default:
		return "", fmt.Errorf("unsupported oauth provider %q", provider)
	}
}

func newAuthSignupCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "signup",
		Short: "Create a QuickPod account (in the console)",
		Long:  "Sign-up needs a browser verification challenge, so accounts are created in the QuickPod console at " + consoleURL + ". Then create an API key and run 'quickpod auth login'.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return consoleOnlyError("Account sign-up")
		},
	}
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return consoleOnlyError("Account sign-up")
	})
	return cmd
}

// consoleOnlyError explains that an action now requires the console's browser verification challenge.
func consoleOnlyError(action string) error {
	return fmt.Errorf("%s needs a browser verification challenge and is no longer available in the CLI; please do it in the QuickPod console at %s", action, consoleURL)
}

func newAuthMeCmd() *cobra.Command {
	var showAPIKey bool
	cmd := &cobra.Command{
		Use:   "me",
		Short: "Show the currently authenticated user profile",
		Long: "Show the currently authenticated user profile.\n\n" +
			"The account's API key is a credential, so only its first and last characters are\n" +
			"shown, in the table and in JSON output alike.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			ctx := context.Background()
			var response map[string]any
			if err := getJSON(ctx, "/update/auth/me", true, &response); err != nil {
				return err
			}
			// A terminal's scrollback, a screen share or a CI log is no place
			// for a credential: the key is shown whole only when asked for,
			// and never in the console's CLI drawer.
			if !showAPIKey || app.BrowserBuild {
				maskProfileSecrets(response)
			}
			rows := [][]string{
				{"id", app.StringValue(response["id"])},
				{"name", app.StringValue(response["name"])},
				{"email", app.StringValue(response["email"])},
				{"user_type", app.StringValue(response["user_type"])},
				{"credit", app.StringValue(response["credit"])},
				{"api_key", app.StringValue(response["api_key"])},
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, rows)
		},
	}
	if !app.BrowserBuild {
		cmd.Flags().BoolVar(&showAPIKey, "show-api-key", false, "print the account's API key in full instead of masked")
	}
	return cmd
}

// profileSecretFields are the fields of the /update/auth/me answer that are
// credentials.
var profileSecretFields = []string{"api_key", "apikey", "api_token", "token"}

// maskProfileSecrets replaces every credential in a profile answer by its
// masked form, so that neither the table nor the JSON output carries it.
func maskProfileSecrets(profile map[string]any) {
	for _, field := range profileSecretFields {
		if value, ok := profile[field].(string); ok && value != "" {
			profile[field] = maskSecret(value)
		}
	}
}

// maskSecret keeps the first and last four characters of a credential, enough
// to tell two keys apart, and nothing of a short one.
func maskSecret(value string) string {
	if len(value) < 16 {
		return "****"
	}
	return value[:4] + "..." + value[len(value)-4:]
}

func newAuthLogoutCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Remove the locally stored auth credential",
		RunE: func(cmd *cobra.Command, args []string) error {
			runtimeConfig.Token = ""
			if err := saveRuntimeConfig(); err != nil {
				return err
			}
			apiClient.SetToken("")
			return renderTableOrJSON(map[string]string{"status": "logged out"}, []string{"KEY", "VALUE"}, [][]string{{"status", "logged out"}})
		},
	}
	return cmd
}

func newAuthTokenCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Print the active auth credential",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if runtimeConfig.Output == "json" {
				return app.PrintJSON(map[string]string{"token": runtimeConfig.Token})
			}
			fmt.Fprintln(os.Stdout, runtimeConfig.Token)
			return nil
		},
	}
	return cmd
}

func newAuthSetTokenCmd() *cobra.Command {
	var token string
	cmd := &cobra.Command{
		Use:     "set-token",
		Aliases: []string{"set-api-key", "set-credential"},
		Short:   "Store an existing auth token or secure API key without logging in",
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(token) == "" {
				reader := bufio.NewReader(os.Stdin)
				fmt.Fprint(os.Stdout, "Token or API key: ")
				value, err := reader.ReadString('\n')
				if err != nil {
					return err
				}
				token = strings.TrimSpace(value)
			}
			if strings.TrimSpace(token) == "" {
				return fmt.Errorf("token or API key is required")
			}
			runtimeConfig.Token = strings.TrimSpace(token)
			if err := saveRuntimeConfig(); err != nil {
				return err
			}
			apiClient.SetToken(runtimeConfig.Token)
			return renderTableOrJSON(map[string]string{"status": "credential stored"}, []string{"KEY", "VALUE"}, [][]string{{"status", "credential stored"}})
		},
	}
	cmd.Flags().StringVar(&token, "value", "", "auth token or secure API key to store")
	return cmd
}

func promptSecret(prompt string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stdout, prompt)
		secret, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stdout)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(secret)), nil
	}

	if prompt != "" {
		fmt.Fprint(os.Stdout, prompt)
	}
	reader := bufio.NewReader(os.Stdin)
	value, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func promptLine(prompt string) (string, error) {
	if prompt != "" {
		fmt.Fprint(os.Stdout, prompt)
	}
	reader := bufio.NewReader(os.Stdin)
	value, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}
