package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
)

func newAccountCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "account",
		Short:   "Inspect account metrics and run user account operations",
		Example: "  quickpod account transactions\n  quickpod account affiliations\n  quickpod account audit-log --output json",
	}

	cmd.AddCommand(newPublicAccountGetCmd("indicators", "/key_indicators", []string{"METRIC", "VALUE"}))
	cmd.AddCommand(newPublicAccountListCmd("monthly-payments", "/monthly_payments", []string{"MONTH", "AMOUNT"}, "yearmonth", "amount"))
	cmd.AddCommand(newPublicAccountListCmd("monthly-spending", "/monthly_spending", []string{"MONTH", "AMOUNT"}, "yearmonth", "amount"))
	cmd.AddCommand(newPublicAccountListCmd("monthly-payouts", "/monthly_payouts", []string{"MONTH", "AMOUNT"}, "yearmonth", "amount"))
	cmd.AddCommand(newPublicAccountListCmd("billing-rate-history", "/billing_rate_history", []string{"TIMESTAMP", "BILLING_RATE"}, "timestamp", "billing_rate"))
	cmd.AddCommand(newAuthedAccountListCmd("transactions", "/update/transactions", []string{"ID", "GATEWAY", "REFERENCE", "STATUS", "AMOUNT", "CREATED"}, "id", "gateway", "gateway_reference", "payment_status", "amount_total", "created_at"))
	cmd.AddCommand(newAuthedAccountListCmd("affiliations", "/update/affiliations", []string{"ID", "NAME", "EMAIL", "CITY", "COUNTRY", "QUALIFIED", "CREATED"}, "id", "name", "email", "geo_city", "geo_country_name", "affiliation_paid", "created_at"))
	cmd.AddCommand(newAuthedAccountListCmd("audit-log", "/audit_log", []string{"ID", "METHOD", "PATH", "STATUS", "TIMESTAMP"}, "id", "http_method", "full_path", "response_code", "timestamp"))
	cmd.AddCommand(newAuthedAccountListCmd("host-earnings", "/host_earnings_history", []string{"CREATED", "EARN/HOUR", "STORAGE/HOUR"}, "created_at", "earnings_per_hour", "storage_per_hour"))
	cmd.AddCommand(newAccountEmailCheckCmd())
	cmd.AddCommand(newAccountContactCmd())
	cmd.AddCommand(newAccountResetAPIKeyCmd())
	cmd.AddCommand(newAccountReverifyEmailCmd())

	return cmd
}

func newPublicAccountGetCmd(use, endpoint string, headers []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Short:   "Fetch public account metrics",
		Example: "  quickpod account " + use,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			var response map[string]any
			if err := getJSON(ctx, endpoint, false, &response); err != nil {
				return err
			}
			rows := make([][]string, 0, len(response))
			for key, value := range response {
				rows = append(rows, []string{key, app.StringValue(value)})
			}
			return renderTableOrJSON(response, headers, rows)
		},
	}
	return cmd
}

func newPublicAccountListCmd(use, endpoint string, headers []string, keys ...string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Short:   "Fetch public time-series data",
		Example: "  quickpod account " + use,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			var items []map[string]any
			if err := getJSON(ctx, endpoint, false, &items); err != nil {
				return err
			}
			return renderTableOrJSON(items, headers, genericRows(items, keys...))
		},
	}
	return cmd
}

func newAuthedAccountListCmd(use, endpoint string, headers []string, keys ...string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Short:   "Fetch authenticated account data",
		Example: "  quickpod account " + use,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			ctx := context.Background()
			var items []map[string]any
			if err := getJSON(ctx, endpoint, true, &items); err != nil {
				return err
			}
			return renderTableOrJSON(items, headers, genericRows(items, keys...))
		},
	}
	return cmd
}

func newAccountEmailCheckCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "email-check",
		Short:   "No longer available (account lookups were removed)",
		Long:    "Looking up whether an account exists for an e-mail address is no longer available. To sign in, use 'quickpod auth login --api-key'. To create an account, use the QuickPod console at " + consoleURL + ".",
		Example: "  quickpod auth login --api-key qpk_...",
		// Old invocations (--email) still get the pointer.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "Account lookups are no longer available. To sign in, use 'quickpod auth login --api-key'. To create an account, use %s\n", consoleURL)
			return nil
		},
	}
	return cmd
}

const contactFormURL = "https://quickpod.io/contact"

func newAccountContactCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "contact",
		Short:   "Show how to contact QuickPod (website contact form)",
		Long:    "Messages to QuickPod are sent through the contact form on the website at " + contactFormURL + ". The form needs a browser verification challenge, so the CLI no longer sends contact requests itself.",
		Example: "  quickpod account contact",
		// Old invocations (--name/--email/--company/--message) still get the pointer.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "Contact requests are sent through the website contact form: %s\n", contactFormURL)
			return nil
		},
	}
	return cmd
}

func newAccountResetAPIKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "reset-api-key",
		Short:   "Reset and fetch your user API key",
		Example: "  quickpod account reset-api-key",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			ctx := context.Background()
			var response map[string]any
			if err := getJSON(ctx, "/update/resetapikey", true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, [][]string{{"api_key", firstNonEmpty(app.StringValue(response["api_key"]), app.StringValue(response["result"]))}})
		},
	}
	return cmd
}

func newAccountReverifyEmailCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "reverify-email",
		Short:   "Resend the verification e-mail (in the console)",
		Long:    "Resending the verification e-mail needs a browser verification challenge, so it is done in the QuickPod console at " + consoleURL + ".",
		Example: "  quickpod account reverify-email",
		RunE: func(cmd *cobra.Command, args []string) error {
			return consoleOnlyError("Resending the verification e-mail")
		},
	}
	return cmd
}
