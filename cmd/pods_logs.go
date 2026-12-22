package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
)

// podLogInterval is how often "pods logs" looks for the delivered log. A
// variable so tests need not wait.
var podLogInterval = 2 * time.Second

// newPodsLogsCmd prints the end of a pod's container log. The API's log route
// only queues the request on the pod's machine: the text arrives in the pod's
// record a few seconds later, so the command waits for it and reads it there.
func newPodsLogsCmd() *cobra.Command {
	var kind string
	var podUUID string
	var wait time.Duration
	var raw bool

	cmd := &cobra.Command{
		Use:     "logs",
		Short:   "Print the end of a GPU or CPU pod's container log",
		Long:    "Asks the pod's machine for the last lines of the container's log, waits until they arrive and prints them. Control characters are removed from the text unless --raw is given.",
		Example: "  quickpod pods logs --kind gpu --pod POD_UUID\n  quickpod pods logs --kind cpu --pod POD_UUID --wait 40s",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if podUUID == "" {
				return fmt.Errorf("--pod is required")
			}
			if kind != "gpu" && kind != "cpu" {
				return fmt.Errorf("--kind must be gpu or cpu")
			}
			route, list := podsAPIPath("podlogs"), "/mypods"
			if app.IsAPIKeyCredential(apiClient.Token) {
				list = "/update/api/gpu_pods"
			}
			if kind == "cpu" {
				route += "_cpu"
				list = strings.Replace(strings.Replace(list, "gpu_pods", "cpu_pods", 1), "/mypods", "/mypods_cpu", 1)
			}
			ctx := context.Background()
			query := url.Values{}
			query.Set("pod_uuid", podUUID)
			if err := getJSONQuery(ctx, route, query, true, nil); err != nil {
				return err
			}

			text, fresh := "", false
			deadline := time.Now().Add(wait)
			for {
				var items []map[string]any
				if err := getJSON(ctx, list, true, &items); err != nil {
					return err
				}
				pod, ok := findMapByAny(items, podUUID, "pod_uuid", "Names")
				if !ok {
					return fmt.Errorf("no %s pod %s in your pod list; if it is a %s pod, pass --kind %s", kind, podUUID, otherKind(kind), otherKind(kind))
				}
				text = app.StringValue(pod["logs"])
				// The machine marks the queued request as done when it has delivered.
				fresh = app.BoolValue(pod["command_successful"]) || !strings.EqualFold(app.StringValue(pod["action"]), "logs")
				if fresh || !time.Now().Before(deadline) {
					break
				}
				time.Sleep(podLogInterval)
			}
			// "No Logs" is what the platform stores for an empty log.
			if strings.EqualFold(strings.TrimSpace(text), "No Logs") {
				text = ""
			}
			if !raw {
				text = printableLog(text)
			}

			out := cmd.OutOrStdout()
			if runtimeConfig.Output == "json" {
				encoder := json.NewEncoder(out)
				encoder.SetIndent("", "  ")
				return encoder.Encode(map[string]any{"pod_uuid": podUUID, "logs": text, "up_to_date": fresh})
			}
			if text != "" {
				fmt.Fprintln(out, strings.TrimRight(text, "\n"))
			}
			switch {
			case !fresh:
				fmt.Fprintf(cmd.ErrOrStderr(), "The pod's machine has not delivered the log within %s; this is the last log it sent, if any. Run the command again in a few seconds.\n", wait)
			case text == "":
				fmt.Fprintln(cmd.ErrOrStderr(), "The container has not written anything yet.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "gpu", "pod kind: gpu or cpu")
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	cmd.Flags().DurationVar(&wait, "wait", 20*time.Second, "how long to wait for the machine to deliver the log")
	cmd.Flags().BoolVar(&raw, "raw", false, "print the log as stored, control characters included")
	return cmd
}

func otherKind(kind string) string {
	if kind == "cpu" {
		return "gpu"
	}
	return "cpu"
}

// printableLog removes control characters from a container's log, so that
// what a program in a pod wrote cannot move the cursor, change colors or
// rewrite the terminal's title. Line breaks and tabs stay.
func printableLog(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)
}
