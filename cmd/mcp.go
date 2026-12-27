package cmd

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/agenttools"
	"quickpod-cli/internal/app"
	"quickpod-cli/internal/mcp"
	"quickpod-cli/internal/version"
)

// `quickpod mcp` gives an AI agent QuickPod as a set of tools over the Model
// Context Protocol: locally over stdio with the stored key, or as an HTTP
// server (`mcp serve`) that takes each caller's agent key from the request.
// What the tools may do is in internal/agenttools.

type mcpLimits struct {
	defaultTTL string
	maxTTL     string
	maxHourly  float64
}

func (l *mcpLimits) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&l.defaultTTL, "default-ttl", "1h", "stop limit of a pod the agent creates without one")
	cmd.Flags().StringVar(&l.maxTTL, "max-ttl", "", "longest stop limit the agent may ask for (default: the API's 30 days)")
	cmd.Flags().Float64Var(&l.maxHourly, "max-hourly", 0, "most expensive offer the agent may rent, in US dollars per hour (0: no check)")
}

func (l *mcpLimits) options() (agenttools.Options, error) {
	var opts agenttools.Options
	var err error
	if opts.DefaultStopAfterMinutes, err = parseTTL(l.defaultTTL); err != nil {
		return opts, fmt.Errorf("--default-ttl: %w", err)
	}
	if opts.DefaultStopAfterMinutes == 0 {
		return opts, fmt.Errorf("--default-ttl cannot be empty: every pod an agent creates has a stop limit")
	}
	if opts.MaxStopAfterMinutes, err = parseTTL(l.maxTTL); err != nil {
		return opts, fmt.Errorf("--max-ttl: %w", err)
	}
	if opts.MaxStopAfterMinutes > 0 && opts.MaxStopAfterMinutes < opts.DefaultStopAfterMinutes {
		return opts, fmt.Errorf("--max-ttl is shorter than --default-ttl")
	}
	if l.maxHourly < 0 {
		return opts, fmt.Errorf("--max-hourly cannot be negative")
	}
	opts.MaxHourlyUSD = l.maxHourly
	return opts, nil
}

func newMCPServer(opts agenttools.Options, logf func(string, ...any)) *mcp.Server {
	return &mcp.Server{
		Name:         "quickpod",
		Version:      version.String(),
		Instructions: agenttools.Instructions,
		Tools:        agenttools.Tools(opts),
		Logf:         logf,
	}
}

func newMCPCmd() *cobra.Command {
	var limits mcpLimits
	var allowFullKey bool
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run as an MCP server: give an AI agent QuickPod as tools",
		Long: "Speaks the Model Context Protocol on standard input and output, for an AI agent on this computer\n" +
			"(Claude Code, Claude Desktop, Cursor, an agent SDK). The agent can search offers, create pods and\n" +
			"jobs, list them, read their logs, change a stop limit, stop and destroy.\n\n" +
			"What it cannot do: run commands in a pod, read SSH keys, start a stopped pod, touch storage,\n" +
			"machines, payments or the account. Every pod it creates has a stop limit.\n\n" +
			"It takes an agent key: an API key with its own daily budget and pod maximum, made in the console\n" +
			"and stored with 'quickpod auth login --profile agent --api-key qpk_...'. With --allow-full-key it\n" +
			"also takes an ordinary API key; QuickPod then sets no budget, and the whole balance is at stake.",
		Example: "  quickpod --profile agent mcp\n  quickpod --profile agent mcp --max-hourly 1 --default-ttl 30m --max-ttl 4h\n  claude mcp add quickpod -- quickpod --profile agent mcp",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if !app.IsAPIKeyCredential(runtimeConfig.Token) {
				return fmt.Errorf("'quickpod mcp' needs an API key (qpk_...), not a console session: %s", apiKeyHelp)
			}
			opts, err := limits.options()
			if err != nil {
				return err
			}
			opts.Client = apiClient
			opts.RequireAgentKey = !allowFullKey
			// Standard output carries the protocol and nothing else.
			logger := log.New(os.Stderr, "quickpod mcp: ", log.LstdFlags)
			if allowFullKey {
				logger.Print("WARNING: --allow-full-key: no budget is set for an ordinary key")
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return newMCPServer(opts, logger.Printf).ServeStdio(ctx, os.Stdin, os.Stdout)
		},
	}
	limits.addFlags(cmd)
	cmd.Flags().BoolVar(&allowFullKey, "allow-full-key", false, "also take an ordinary API key (no budget, no pod maximum)")
	cmd.AddCommand(newMCPServeCmd())
	return cmd
}

func newMCPServeCmd() *cobra.Command {
	var limits mcpLimits
	var listen, path, apiURL, addressHeader string
	var origins []string
	var perMinute int
	var oauth mcp.OAuth
	var domainChallenges []string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the MCP server over HTTP for many callers, each with their own agent key",
		Long: "Serves the same tools over HTTP (POST a JSON-RPC message, the answer comes back as JSON).\n" +
			"Each request carries its caller's agent key (Authorization: Bearer qpk_...); the server stores\n" +
			"no key, keeps no session and writes no key, argument or result to its log. Only agent keys are\n" +
			"taken. Put it behind TLS; it listens on the loopback address unless told otherwise.\n\n" +
			"With --oauth-resource the server also tells MCP clients how a person signs in instead of pasting a\n" +
			"key: it publishes the two discovery documents under /.well-known/ and names them in its 401 answer.\n" +
			"It still issues and stores nothing: the sign-in happens at the addresses you give, and the access\n" +
			"token that comes back is an agent key.",
		Example: "  quickpod mcp serve --listen 127.0.0.1:8765\n  quickpod mcp serve --listen 0.0.0.0:8765 --client-address-header CF-Connecting-IP --max-hourly 5",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			base, err := limits.options()
			if err != nil {
				return err
			}
			apiBase, err := app.NormalizeBaseURL(apiURL)
			if err != nil {
				return fmt.Errorf("--api-url: %w", err)
			}
			if !strings.HasPrefix(path, "/") {
				return fmt.Errorf("--path must start with /")
			}
			logger := log.New(os.Stderr, "", log.LstdFlags|log.LUTC)
			// Sign-in for people (OAuth): on when --oauth-resource is given.
			resourceMetadataURL := ""
			if oauth.Resource != "" {
				oauth.Scopes = []string{"pods:read", "pods:write"}
				if err := oauth.Validate(); err != nil {
					return fmt.Errorf("--oauth-*: %w", err)
				}
				if u, err := url.Parse(oauth.Resource); err != nil || u.EscapedPath() != path {
					return fmt.Errorf("--oauth-resource must end in the endpoint's path %s", path)
				}
				resourceMetadataURL = oauth.ResourceMetadataURL()
			} else if oauth.AuthorizationEndpoint != "" || oauth.TokenEndpoint != "" || oauth.RegistrationEndpoint != "" || oauth.RevocationEndpoint != "" {
				return fmt.Errorf("--oauth-resource is required with the other --oauth flags")
			}
			handler := mcp.HTTPHandler(mcp.HTTPOptions{
				NewServer: func(credential string) *mcp.Server {
					opts := base
					opts.Client = app.NewClient(apiBase, credential)
					opts.RequireAgentKey = true
					// The API would see this server's address as "the caller's".
					opts.ExplicitAddressOnly = true
					return newMCPServer(opts, logger.Printf)
				},
				ValidCredential:   validAgentKeyShape,
				AllowedOrigins:    origins,
				RequestsPerMinute: perMinute,
				ClientAddress:     func(r *http.Request) string { return clientAddress(r, addressHeader) },
				Logf:              logger.Printf,

				ResourceMetadataURL: resourceMetadataURL,
			})
			mux := http.NewServeMux()
			mux.Handle(path, handler)
			seenChallenge := map[string]bool{}
			for _, setting := range domainChallenges {
				name, token, err := mcp.ParseDomainChallenge(setting)
				if err != nil {
					return fmt.Errorf("--domain-challenge: %w", err)
				}
				if seenChallenge[name] {
					return fmt.Errorf("--domain-challenge: %s is given twice", name)
				}
				seenChallenge[name] = true
				mcp.RegisterDomainChallenge(mux, name, token)
			}
			if resourceMetadataURL != "" {
				oauth.Register(mux)
			}
			mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte("ok\n"))
			})
			server := &http.Server{
				Addr:              listen,
				Handler:           mux,
				ReadHeaderTimeout: 10 * time.Second,
				ReadTimeout:       30 * time.Second,
				WriteTimeout:      120 * time.Second,
				IdleTimeout:       120 * time.Second,
				MaxHeaderBytes:    16 << 10,
				ErrorLog:          logger,
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			go func() {
				<-ctx.Done()
				shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_ = server.Shutdown(shutdown)
			}()
			logger.Printf("quickpod mcp %s: listening on %s%s, API %s, agent keys only", version.String(), listen, path, apiBase)
			if resourceMetadataURL != "" {
				logger.Printf("sign-in for people (OAuth) announced: resource %s, authorization at %s", oauth.Resource, oauth.AuthorizationEndpoint)
			}
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		},
	}
	limits.addFlags(cmd)
	cmd.Flags().StringVar(&listen, "listen", "127.0.0.1:8765", "address to listen on")
	cmd.Flags().StringVar(&path, "path", "/mcp", "path of the MCP endpoint")
	cmd.Flags().StringVar(&apiURL, "api-url", app.DefaultBaseURL, "QuickPod API the tools call")
	cmd.Flags().StringSliceVar(&origins, "allowed-origin", nil, "browser Origin allowed to call (repeatable); any other Origin is refused")
	cmd.Flags().IntVar(&perMinute, "requests-per-minute", 120, "requests per minute for one key")
	cmd.Flags().StringVar(&oauth.Resource, "oauth-resource", "", "this endpoint's public address (https://host/mcp); given: announce sign-in for people (OAuth) with the addresses below")
	cmd.Flags().StringVar(&oauth.AuthorizationEndpoint, "oauth-authorize-url", "", "where a person approves the application (the console's approval page)")
	cmd.Flags().StringVar(&oauth.TokenEndpoint, "oauth-token-url", "", "where the application exchanges its code for an agent key")
	cmd.Flags().StringVar(&oauth.RegistrationEndpoint, "oauth-register-url", "", "where an application registers itself")
	cmd.Flags().StringVar(&oauth.RevocationEndpoint, "oauth-revoke-url", "", "where an application gives its key back (optional)")
	cmd.Flags().StringArrayVar(&domainChallenges, "domain-challenge", nil, "name=token: serve the token as plain text at /.well-known/<name>, for a directory that asks for proof of the host (repeatable)")
	cmd.Flags().StringVar(&oauth.Documentation, "oauth-docs-url", "", "a page for people about connecting an application (optional)")
	cmd.Flags().StringVar(&addressHeader, "client-address-header", "", "header that carries the caller's address, set by YOUR proxy (e.g. CF-Connecting-IP); empty: the connection's address")
	return cmd
}

// validAgentKeyShape: a QuickPod key by its form (qpk_<16 hex>.<secret>),
// before it is sent anywhere.
func validAgentKeyShape(credential string) bool {
	if len(credential) < 30 || len(credential) > 200 || !strings.HasPrefix(credential, "qpk_") {
		return false
	}
	prefix, secret, found := strings.Cut(strings.TrimPrefix(credential, "qpk_"), ".")
	if !found || prefix == "" || secret == "" {
		return false
	}
	for _, r := range prefix + secret {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// clientAddress is the caller's address for rate limiting: the named header
// when the operator's own proxy sets it, else the connection's address.
func clientAddress(r *http.Request, header string) string {
	if header != "" {
		if value := strings.TrimSpace(r.Header.Get(header)); value != "" && net.ParseIP(value) != nil {
			return value
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
