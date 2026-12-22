package cmd

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
)

// A pod's stop limit (--ttl, --max-spend), waiting for a pod's state, and the
// route helper the pod commands share.

// podsAPIPath is the route of a pod action. With an API key (qpk_...) it is
// the key route under /update/api, the one that also takes agent keys; with a
// console session it is the console's route.
func podsAPIPath(route string) string {
	if apiClient != nil && app.IsAPIKeyCredential(apiClient.Token) {
		return "/update/api/" + route
	}
	return "/update/" + route
}

// parseTTL reads a time limit such as 90m, 2h, 1d or a bare number of
// minutes, and returns whole minutes. Empty means no limit.
func parseTTL(value string) (int, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return 0, nil
	}
	if minutes, err := strconv.Atoi(value); err == nil {
		value = fmt.Sprintf("%dm", minutes)
	}
	var total time.Duration
	if strings.HasSuffix(value, "d") {
		days, err := strconv.ParseFloat(strings.TrimSuffix(value, "d"), 64)
		if err != nil {
			return 0, fmt.Errorf("invalid --ttl %q: use 90m, 2h or 1d", value)
		}
		total = time.Duration(days * 24 * float64(time.Hour))
	} else {
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return 0, fmt.Errorf("invalid --ttl %q: use 90m, 2h or 1d", value)
		}
		total = parsed
	}
	minutes := int(total / time.Minute)
	if minutes < 10 || minutes > 30*24*60 {
		return 0, fmt.Errorf("--ttl must be between 10 minutes and 30 days")
	}
	return minutes, nil
}

// flattenStopLimit copies the fields of the answer's stop_limit to the top,
// so the table shows them; JSON output keeps the object as well.
func flattenStopLimit(response map[string]any) map[string]any {
	limit := app.MapValue(response, "stop_limit")
	if limit == nil {
		return response
	}
	out := make(map[string]any, len(response)+4)
	for key, value := range response {
		out[key] = value
	}
	if !app.BoolValue(limit["set"]) {
		out["stop_limit_error"] = firstNonEmpty(app.StringValue(limit["error"]), "the stop limit was not set")
		return out
	}
	if stopAt := int64(app.FloatValue(limit["stop_at"])); stopAt > 0 {
		out["stop_at"] = time.UnixMilli(stopAt).UTC().Format(time.RFC3339)
	}
	out["stops_in_minutes"] = limit["minutes_from_now"]
	out["spend_until_stop_usd"] = limit["spend_until_stop_usd"]
	out["stop_basis"] = limit["basis"]
	return out
}

func newPodsLimitCmd() *cobra.Command {
	var podUUID, ttl string
	var maxSpend float64
	var clear bool
	cmd := &cobra.Command{
		Use:   "limit",
		Short: "Set, change or remove a running pod's stop limit",
		Long: "A pod with a stop limit stops by itself: after a time (--ttl), before a spending cap is\n" +
			"reached (--max-spend), or at the earlier of the two, counted from now. Stopping a pod\n" +
			"clears its limit. A stopped pod still costs storage until it is destroyed.",
		Example: "  quickpod pods limit --pod POD_UUID --ttl 2h\n  quickpod pods limit --pod POD_UUID --max-spend 5\n  quickpod pods limit --pod POD_UUID --clear",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if strings.TrimSpace(podUUID) == "" {
				return fmt.Errorf("--pod is required")
			}
			body := map[string]any{"pod_uuid": strings.TrimSpace(podUUID)}
			if clear {
				if ttl != "" || maxSpend != 0 {
					return fmt.Errorf("--clear goes alone")
				}
				body["clear"] = true
			} else {
				minutes, err := parseTTL(ttl)
				if err != nil {
					return err
				}
				if minutes == 0 && maxSpend <= 0 {
					return fmt.Errorf("give --ttl, --max-spend or both (or --clear)")
				}
				if minutes > 0 {
					body["stop_after_minutes"] = minutes
				}
				if maxSpend > 0 {
					body["max_spend_usd"] = maxSpend
				}
			}
			var response map[string]any
			if err := postJSON(context.Background(), podsAPIPath("pod_stop_limit"), body, true, &response); err != nil {
				return err
			}
			response = flattenStopLimit(response)
			if clear {
				response["stop_limit"] = "none"
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedKeyValueRows(response, "status", "pod_uuid", "stop_at", "stops_in_minutes", "spend_until_stop_usd", "stop_basis"))
		},
	}
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	cmd.Flags().StringVar(&ttl, "ttl", "", "stop after this long from now: 90m, 2h, 1d")
	cmd.Flags().Float64Var(&maxSpend, "max-spend", 0, "stop before the running cost from now on passes this many US dollars")
	cmd.Flags().BoolVar(&clear, "clear", false, "remove the limit")
	return cmd
}

// podState reads one pod's State from the pod list ("" when it is not there).
func podState(ctx context.Context, kind, podUUID string) (string, error) {
	endpoint := "/mypods"
	if kind == "cpu" {
		endpoint = "/mypods_cpu"
	}
	if app.IsAPIKeyCredential(apiClient.Token) {
		endpoint = "/update/api/gpu_pods"
		if kind == "cpu" {
			endpoint = "/update/api/cpu_pods"
		}
	}
	var items []map[string]any
	if err := getJSON(ctx, endpoint, true, &items); err != nil {
		return "", err
	}
	item, ok := findMapByAny(items, podUUID, "pod_uuid", "Names")
	if !ok {
		return "", nil
	}
	return strings.ToLower(app.StringValue(item["State"])), nil
}

// waitForPodState polls until the pod is in the wanted state ("running",
// "exited", or "gone" for a pod that left the list). It returns the last
// state seen.
func waitForPodState(ctx context.Context, kind, podUUID, want string, timeout time.Duration) (string, error) {
	if strings.TrimSpace(podUUID) == "" {
		return "", fmt.Errorf("no pod to wait for")
	}
	deadline := time.Now().Add(timeout)
	last := ""
	failures := 0
	for {
		state, err := podState(ctx, kind, podUUID)
		if err != nil {
			// One failed read is not the pod's state: try again, a few times.
			if failures++; failures > 5 {
				return last, err
			}
		} else {
			failures = 0
			if state == "" {
				state = "gone"
			}
			last = state
			if state == want {
				return state, nil
			}
		}
		if time.Now().After(deadline) {
			return last, fmt.Errorf("pod %s is %q after %s, not %q (it keeps going: check it with 'quickpod pods get')", podUUID, firstNonEmpty(last, "unknown"), timeout, want)
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func newPodsWaitCmd() *cobra.Command {
	var kind, podUUID, want string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:     "wait",
		Short:   "Wait until a pod is running, exited or gone",
		Example: "  quickpod pods wait --pod POD_UUID --for running\n  quickpod pods wait --kind cpu --pod POD_UUID --for exited --timeout 2h",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			want = strings.ToLower(strings.TrimSpace(want))
			if want != "running" && want != "exited" && want != "gone" {
				return fmt.Errorf("--for must be running, exited or gone")
			}
			state, err := waitForPodState(context.Background(), kind, strings.TrimSpace(podUUID), want, timeout)
			result := map[string]any{"pod_uuid": podUUID, "state": state}
			if renderErr := renderTableOrJSON(result, []string{"KEY", "VALUE"}, orderedKeyValueRows(result, "pod_uuid", "state")); renderErr != nil {
				return renderErr
			}
			return err
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "gpu", "pod kind: gpu or cpu")
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	cmd.Flags().StringVar(&want, "for", "running", "state to wait for: running, exited or gone")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long to wait")
	return cmd
}
