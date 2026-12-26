package cmd

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
)

// Cluster commands added 2026-12-22: estimate, replica restart / recreate /
// reallocate / keep, service access, events and the job queue. They call the
// same routes as the console.

func newClustersEstimateCmd() *cobra.Command {
	var podType string
	var replicas, disk, numGPUs, minMemory, minCPUs int
	var gpuTypes []string
	var maxPrice float64
	var interruptible, sameMachineAllowed bool
	cmd := &cobra.Command{
		Use:     "estimate",
		Short:   "Show how many free machines fit a cluster's requirements and what they cost",
		Example: "  quickpod clusters estimate --type GPU --replicas 3 --gpu-type \"RTX 4090\" --gpu-type \"RTX 3090\" --max-price 0.5",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			placement := map[string]any{"distinct_machines": !sameMachineAllowed}
			if len(gpuTypes) > 0 {
				placement["gpu_types"] = gpuTypes
			}
			if maxPrice > 0 {
				placement["max_hourly_cost"] = maxPrice
			}
			if interruptible {
				placement["interruptible"] = true
			}
			payload := map[string]any{
				"pod_type":  strings.ToUpper(podType),
				"replicas":  replicas,
				"disk_size": disk,
				"hardware":  map[string]any{"num_gpus": numGPUs, "min_memory_gb": minMemory, "min_cpus": minCPUs},
				"placement": placement,
			}
			var response map[string]any
			if err := postJSON(context.Background(), "/update/auth/pod_clusters/estimate", payload, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "available", "distinct_machines", "replicas", "enough", "hourly_cost", "min_replica_hourly_cost", "max_replica_hourly_cost", "by_gpu_type"))
		},
	}
	cmd.Flags().StringVar(&podType, "type", "GPU", "GPU or CPU")
	cmd.Flags().IntVar(&replicas, "replicas", 1, "replica count")
	cmd.Flags().IntVar(&disk, "disk", 0, "disk per replica in GB")
	cmd.Flags().IntVar(&numGPUs, "gpus", 0, "GPUs per replica (GPU clusters; default 1)")
	cmd.Flags().IntVar(&minMemory, "min-memory", 0, "least system memory per replica in GB")
	cmd.Flags().IntVar(&minCPUs, "min-cpus", 0, "least CPU threads per replica")
	cmd.Flags().StringSliceVar(&gpuTypes, "gpu-type", nil, "repeatable: GPU models a replica may run on")
	cmd.Flags().Float64Var(&maxPrice, "max-price", 0, "price limit per replica and hour")
	cmd.Flags().BoolVar(&interruptible, "interruptible", false, "price and filter for interruptible replicas")
	cmd.Flags().BoolVar(&sameMachineAllowed, "allow-same-machine", false, "allow two replicas on one machine")
	return cmd
}

func newClustersEventsCmd() *cobra.Command {
	var clusterID, before int64
	cmd := &cobra.Command{
		Use:     "events",
		Short:   "List what happened to a cluster and its replicas, newest first",
		Example: "  quickpod clusters events --id 12",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if clusterID <= 0 {
				return fmt.Errorf("--id is required")
			}
			query := url.Values{}
			if before > 0 {
				query.Set("before", fmt.Sprintf("%d", before))
			}
			var response map[string]any
			if err := getJSONQuery(context.Background(), fmt.Sprintf("/update/auth/pod_clusters/%d/events", clusterID), query, true, &response); err != nil {
				return err
			}
			events := app.SliceValue(response, "events")
			rows := make([][]string, 0, len(events))
			for _, raw := range events {
				event, _ := raw.(map[string]any)
				rows = append(rows, []string{app.StringValue(event["id"]), displayValue(event["created_at"]), app.StringValue(event["kind"]), valueOrDash(app.StringValue(event["replica_index"])), app.Truncate(app.StringValue(event["message"]), 90)})
			}
			return renderTableOrJSON(response, []string{"ID", "TIME", "KIND", "REPLICA", "MESSAGE"}, rows)
		},
	}
	cmd.Flags().Int64Var(&clusterID, "id", 0, "cluster ID")
	cmd.Flags().Int64Var(&before, "before", 0, "only events older than this event ID")
	return cmd
}

// newClusterReplicaActionCmd covers restart, recreate and reallocate: the same
// call shape, three different depths.
func newClusterReplicaActionCmd(action, short string) *cobra.Command {
	var clusterID, replicaID int64
	cmd := &cobra.Command{
		Use:     action,
		Short:   short,
		Example: fmt.Sprintf("  quickpod clusters replicas %s --cluster-id 12 --replica-id 44", action),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if clusterID <= 0 || replicaID <= 0 {
				return fmt.Errorf("--cluster-id and --replica-id are required")
			}
			var response map[string]any
			if err := postJSON(context.Background(), fmt.Sprintf("/update/auth/pod_clusters/%d/replicas/%d/%s", clusterID, replicaID, action), map[string]any{}, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "result", "message", "id", "name", "desired_replicas"))
		},
	}
	cmd.Flags().Int64Var(&clusterID, "cluster-id", 0, "cluster ID")
	cmd.Flags().Int64Var(&replicaID, "replica-id", 0, "replica ID")
	return cmd
}

func newClusterReplicasKeepCmd() *cobra.Command {
	var clusterID, replicaID int64
	var cost int
	cmd := &cobra.Command{
		Use:     "keep",
		Short:   "Set how late a replica is removed on a scale-down (higher = kept longer, 0 = default)",
		Example: "  quickpod clusters replicas keep --cluster-id 12 --replica-id 44 --cost 1000",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if clusterID <= 0 || replicaID <= 0 {
				return fmt.Errorf("--cluster-id and --replica-id are required")
			}
			var response map[string]any
			if err := putJSON(context.Background(), fmt.Sprintf("/update/auth/pod_clusters/%d/replicas/%d/deletion_cost", clusterID, replicaID), map[string]any{"deletion_cost": cost}, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "result", "replica_id", "deletion_cost"))
		},
	}
	cmd.Flags().Int64Var(&clusterID, "cluster-id", 0, "cluster ID")
	cmd.Flags().Int64Var(&replicaID, "replica-id", 0, "replica ID")
	cmd.Flags().IntVar(&cost, "cost", 1000, "deletion cost; a scale-down removes the lowest first")
	return cmd
}

func newClusterServicesAccessCmd() *cobra.Command {
	var clusterID, serviceID int64
	var requireToken, open, rotate bool
	var loadBalancer string
	var maxConnections, timeout int
	var failureThreshold, successThreshold, startupGrace, restartAfterFailures int
	cmd := &cobra.Command{
		Use:   "access",
		Short: "Set who may call a service address and how its requests are spread",
		Long:  "With --require-token the service address answers only requests that carry the service's access token (header QuickPod-Access-Token, or Authorization: Bearer). The token is printed once, when it is created or replaced.\n\nHealth checks run about every 30 seconds. --failure-threshold and --success-threshold say how many checks in a row take a replica out or put it back; --restart-after-failures restarts the container of a replica that keeps failing (disk kept, one replica of a cluster at a time), and --startup-grace gives a slow application time to start first.",
		Example: "  quickpod clusters services access --cluster-id 12 --service-id 3 --require-token\n" +
			"  quickpod clusters services access --cluster-id 12 --service-id 3 --rotate-token\n" +
			"  quickpod clusters services access --cluster-id 12 --service-id 3 --load-balancer least_connections --max-connections 1\n" +
			"  quickpod clusters services access --cluster-id 12 --service-id 3 --failure-threshold 3 --restart-after-failures 6 --startup-grace 300",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if clusterID <= 0 || serviceID <= 0 {
				return fmt.Errorf("--cluster-id and --service-id are required")
			}
			if requireToken && open {
				return fmt.Errorf("--require-token and --open exclude each other")
			}
			payload := map[string]any{}
			if requireToken {
				payload["auth_required"] = true
			}
			if open {
				payload["auth_required"] = false
			}
			if rotate {
				payload["rotate_token"] = true
			}
			if cmd.Flags().Changed("load-balancer") {
				payload["load_balancer"] = loadBalancer
			}
			if cmd.Flags().Changed("max-connections") {
				payload["max_connections_per_replica"] = maxConnections
			}
			if cmd.Flags().Changed("timeout") {
				payload["request_timeout_seconds"] = timeout
			}
			// Health check settings: sent only when given, so the others stay as they are.
			if cmd.Flags().Changed("failure-threshold") {
				if failureThreshold < 1 || failureThreshold > 10 {
					return fmt.Errorf("--failure-threshold must be 1 to 10")
				}
				payload["failure_threshold"] = failureThreshold
			}
			if cmd.Flags().Changed("success-threshold") {
				if successThreshold < 1 || successThreshold > 10 {
					return fmt.Errorf("--success-threshold must be 1 to 10")
				}
				payload["success_threshold"] = successThreshold
			}
			if cmd.Flags().Changed("startup-grace") {
				if startupGrace < 0 || startupGrace > 3600 {
					return fmt.Errorf("--startup-grace must be 0 to 3600 seconds")
				}
				payload["startup_grace_seconds"] = startupGrace
			}
			if cmd.Flags().Changed("restart-after-failures") {
				if restartAfterFailures != 0 && (restartAfterFailures < 2 || restartAfterFailures > 100) {
					return fmt.Errorf("--restart-after-failures must be 0 (never) or 2 to 100")
				}
				payload["restart_after_failures"] = restartAfterFailures
			}
			if len(payload) == 0 {
				return fmt.Errorf("nothing to change: give at least one of --require-token, --open, --rotate-token, --load-balancer, --max-connections, --timeout, --failure-threshold, --success-threshold, --startup-grace, --restart-after-failures")
			}
			var response map[string]any
			if err := putJSON(context.Background(), fmt.Sprintf("/update/auth/pod_clusters/%d/services/%d/access", clusterID, serviceID), payload, true, &response); err != nil {
				return err
			}
			flat := map[string]any{}
			if service, ok := response["service"].(map[string]any); ok {
				for _, key := range []string{"id", "name", "endpoint_url", "auth_required", "auth_token_hint", "load_balancer", "max_connections_per_replica", "request_timeout_seconds", "failure_threshold", "success_threshold", "startup_grace_seconds", "restart_after_failures"} {
					flat[key] = service[key]
				}
			}
			if token := app.StringValue(response["access_token"]); token != "" {
				flat["access_token"] = token
				fmt.Fprintln(os.Stderr, "The access token is shown once. Store it now.")
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(flat, "id", "name", "endpoint_url", "auth_required", "auth_token_hint", "access_token", "load_balancer", "max_connections_per_replica", "request_timeout_seconds", "failure_threshold", "success_threshold", "startup_grace_seconds", "restart_after_failures"))
		},
	}
	cmd.Flags().Int64Var(&clusterID, "cluster-id", 0, "cluster ID")
	cmd.Flags().Int64Var(&serviceID, "service-id", 0, "service ID")
	cmd.Flags().BoolVar(&requireToken, "require-token", false, "answer only requests that carry the access token")
	cmd.Flags().BoolVar(&open, "open", false, "answer every request (no token)")
	cmd.Flags().BoolVar(&rotate, "rotate-token", false, "issue a new token; the old one stops working at once")
	cmd.Flags().StringVar(&loadBalancer, "load-balancer", "", "round_robin or least_connections")
	cmd.Flags().IntVar(&maxConnections, "max-connections", 0, "requests at a time per replica (0 = no limit)")
	cmd.Flags().IntVar(&timeout, "timeout", 0, "seconds to wait for the first answer (0 = default)")
	cmd.Flags().IntVar(&failureThreshold, "failure-threshold", 1, "failed checks in a row before a replica is taken out (1 to 10)")
	cmd.Flags().IntVar(&successThreshold, "success-threshold", 1, "passed checks in a row before a replica is put back (1 to 10)")
	cmd.Flags().IntVar(&startupGrace, "startup-grace", 0, "seconds a replica gets to start before restarts apply (0 to 3600)")
	cmd.Flags().IntVar(&restartAfterFailures, "restart-after-failures", 0, "restart the replica's container after this many failed checks in a row (0 = never, or 2 to 100)")
	return cmd
}

func newClusterJobsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "jobs",
		Short: "Queue requests for a cluster and read their answers",
		Long:  "A job is one request to a service of the cluster. It waits until a ready replica is free, goes to that replica alone, and its answer is kept for seven days.",
	}
	cmd.AddCommand(newClusterJobsListCmd(), newClusterJobsCreateCmd(), newClusterJobsGetCmd(), newClusterJobsCancelCmd())
	return cmd
}

func clusterJobRow(job map[string]any) []string {
	return []string{app.StringValue(job["id"]), app.StringValue(job["status"]), app.StringValue(job["method"]) + " " + app.Truncate(app.StringValue(job["path"]), 40), valueOrDash(app.StringValue(job["replica_index"])), app.StringValue(job["attempts"]) + "/" + app.StringValue(job["max_attempts"]), valueOrDash(app.StringValue(job["http_status"])), app.Truncate(app.StringValue(job["error"]), 40)}
}

var clusterJobHeaders = []string{"ID", "STATUS", "REQUEST", "REPLICA", "ATTEMPTS", "HTTP", "ERROR"}

func newClusterJobsListCmd() *cobra.Command {
	var clusterID int64
	var status string
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List a cluster's recent jobs",
		Example: "  quickpod clusters jobs list --cluster-id 12 --status pending",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if clusterID <= 0 {
				return fmt.Errorf("--cluster-id is required")
			}
			query := url.Values{}
			if status != "" {
				query.Set("status", status)
			}
			var response map[string]any
			if err := getJSONQuery(context.Background(), fmt.Sprintf("/update/auth/pod_clusters/%d/jobs", clusterID), query, true, &response); err != nil {
				return err
			}
			jobs := app.SliceValue(response, "jobs")
			rows := make([][]string, 0, len(jobs))
			for _, raw := range jobs {
				if job, ok := raw.(map[string]any); ok {
					rows = append(rows, clusterJobRow(job))
				}
			}
			return renderTableOrJSON(response, clusterJobHeaders, rows)
		},
	}
	cmd.Flags().Int64Var(&clusterID, "cluster-id", 0, "cluster ID")
	cmd.Flags().StringVar(&status, "status", "", "pending, running, succeeded, failed or cancelled")
	return cmd
}

// parseJobHeaderFlags turns "Name: value" flags into the headers of a job.
func parseJobHeaderFlags(flags []string) (map[string]string, error) {
	headers := make(map[string]string, len(flags))
	for _, flag := range flags {
		name, value, found := strings.Cut(flag, ":")
		name = strings.TrimSpace(name)
		if !found || name == "" || strings.ContainsAny(name, " \t") {
			return nil, fmt.Errorf("--header must look like 'Name: value' (got a header without a name or a colon)")
		}
		headers[name] = strings.TrimSpace(value)
	}
	return headers, nil
}

func newClusterJobsCreateCmd() *cobra.Command {
	var clusterID, serviceID int64
	var method, path, payload, payloadFile, contentType string
	var maxAttempts, timeout int
	var headerFlags []string
	cmd := &cobra.Command{
		Use:     "create",
		Short:   "Queue one request for a cluster service",
		Example: "  quickpod clusters jobs create --cluster-id 12 --path /v1/completions --payload '{\"prompt\":\"hello\"}'\n  quickpod clusters jobs create --cluster-id 12 --service-id 3 --path /run --payload-file ./input.json\n  quickpod clusters jobs create --cluster-id 12 --path /embed --payload '{\"inputs\":\"hello\"}' --header 'Authorization: Bearer app-key'",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if clusterID <= 0 {
				return fmt.Errorf("--cluster-id is required")
			}
			if payloadFile != "" {
				raw, err := app.ReadLocalFile(payloadFile)
				if err != nil {
					return err
				}
				payload = string(raw)
			}
			body := map[string]any{"path": path, "payload": payload}
			if serviceID > 0 {
				body["service_id"] = serviceID
			}
			if method != "" {
				body["method"] = strings.ToUpper(method)
			}
			if contentType != "" {
				body["content_type"] = contentType
			}
			if maxAttempts > 0 {
				body["max_attempts"] = maxAttempts
			}
			if len(headerFlags) > 0 {
				headers, err := parseJobHeaderFlags(headerFlags)
				if err != nil {
					return err
				}
				body["headers"] = headers
			}
			if timeout > 0 {
				body["timeout_seconds"] = timeout
			}
			var response map[string]any
			if err := postJSON(context.Background(), fmt.Sprintf("/update/auth/pod_clusters/%d/jobs", clusterID), body, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, clusterJobHeaders, [][]string{clusterJobRow(response)})
		},
	}
	cmd.Flags().Int64Var(&clusterID, "cluster-id", 0, "cluster ID")
	cmd.Flags().Int64Var(&serviceID, "service-id", 0, "service ID (default: the cluster's first service)")
	cmd.Flags().StringVar(&method, "method", "", "HTTP method (default POST)")
	cmd.Flags().StringVar(&path, "path", "/", "request path on the service")
	cmd.Flags().StringVar(&payload, "payload", "", "request body")
	cmd.Flags().StringVar(&payloadFile, "payload-file", "", "read the request body from a file")
	cmd.Flags().StringArrayVar(&headerFlags, "header", nil, "repeatable: 'Name: value' sent to the replica with the request (for an application that asks for its own key; stored encrypted, removed when the job ends, never returned)")
	cmd.Flags().StringVar(&contentType, "content-type", "", "content type of the body (default application/json)")
	cmd.Flags().IntVar(&maxAttempts, "max-attempts", 0, "attempts before the job counts as failed (default 3)")
	cmd.Flags().IntVar(&timeout, "timeout", 0, "seconds one attempt may take (default 300)")
	return cmd
}

func newClusterJobsGetCmd() *cobra.Command {
	var clusterID, jobID int64
	var outputOnly bool
	cmd := &cobra.Command{
		Use:     "get",
		Short:   "Show one job with its answer",
		Example: "  quickpod clusters jobs get --cluster-id 12 --job-id 801\n  quickpod clusters jobs get --cluster-id 12 --job-id 801 --output-only > answer.json",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if clusterID <= 0 || jobID <= 0 {
				return fmt.Errorf("--cluster-id and --job-id are required")
			}
			var response map[string]any
			if err := getJSON(context.Background(), fmt.Sprintf("/update/auth/pod_clusters/%d/jobs/%d", clusterID, jobID), true, &response); err != nil {
				return err
			}
			if outputOnly {
				fmt.Fprint(os.Stdout, app.StringValue(response["output"]))
				return nil
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "id", "status", "method", "path", "replica_index", "attempts", "max_attempts", "http_status", "error", "created_at", "started_at", "finished_at", "output"))
		},
	}
	cmd.Flags().Int64Var(&clusterID, "cluster-id", 0, "cluster ID")
	cmd.Flags().Int64Var(&jobID, "job-id", 0, "job ID")
	cmd.Flags().BoolVar(&outputOnly, "output-only", false, "print only the job's answer")
	return cmd
}

func newClusterJobsCancelCmd() *cobra.Command {
	var clusterID, jobID int64
	cmd := &cobra.Command{
		Use:     "cancel",
		Short:   "Cancel a job that has not started",
		Example: "  quickpod clusters jobs cancel --cluster-id 12 --job-id 801",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if clusterID <= 0 || jobID <= 0 {
				return fmt.Errorf("--cluster-id and --job-id are required")
			}
			var response map[string]any
			if err := deleteJSON(context.Background(), fmt.Sprintf("/update/auth/pod_clusters/%d/jobs/%d", clusterID, jobID), url.Values{}, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "result", "id", "status"))
		},
	}
	cmd.Flags().Int64Var(&clusterID, "cluster-id", 0, "cluster ID")
	cmd.Flags().Int64Var(&jobID, "job-id", 0, "job ID")
	return cmd
}
