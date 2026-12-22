package cmd

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
)

func newPodsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "pods",
		Short:   "Manage GPU and CPU pods",
		Example: "  quickpod pods list --kind gpu --wide\n  quickpod pods get --kind gpu --pod POD_UUID\n  quickpod pods create --kind gpu --template TEMPLATE_UUID --offer 12345 --disk 50 --name trainer\n  quickpod pods logs --kind gpu --pod POD_UUID\n  quickpod pods access allow --pod POD_UUID\n  quickpod pods ssh-key --pod POD_UUID --out ~/.ssh/pod.pem\n  quickpod pods destroy --kind cpu --pod POD_UUID",
	}

	cmd.AddCommand(newPodsListCmd())
	cmd.AddCommand(newPodsGetCmd())
	cmd.AddCommand(newPodsHistoryCmd())
	cmd.AddCommand(newPodsCreateCmd())
	cmd.AddCommand(newPodsResetCmd())
	cmd.AddCommand(newPodLifecycleCmd("start"))
	cmd.AddCommand(newPodLifecycleCmd("stop"))
	cmd.AddCommand(newPodLifecycleCmd("restart"))
	cmd.AddCommand(newPodLifecycleCmd("destroy"))
	cmd.AddCommand(newPodLifecycleCmd("logs"))
	cmd.AddCommand(newPodsRenameCmd())
	cmd.AddCommand(newPodsLimitCmd())
	cmd.AddCommand(newPodsWaitCmd())
	cmd.AddCommand(newPodsAccessCmd())
	cmd.AddCommand(newPodsSSHKeyCmd())

	return cmd
}

func newPodsListCmd() *cobra.Command {
	var kind string
	var wide bool
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List your GPU or CPU pods",
		Example: "  quickpod pods list --kind gpu\n  quickpod pods list --kind cpu --wide\n  quickpod pods list --kind cpu --output json",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			ctx := context.Background()
			endpoint := "/mypods"
			if kind == "cpu" {
				endpoint = "/mypods_cpu"
			}
			var items []map[string]any
			if err := getJSON(ctx, endpoint, true, &items); err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				if wide {
					rows = append(rows, []string{
						app.StringValue(item["id"]),
						app.Truncate(firstNonEmpty(app.StringValue(item["altname"]), app.StringValue(item["Names"])), 28),
						valueOrDash(firstNonEmpty(app.StringValue(item["pod_type"]), strings.ToUpper(kind))),
						valueOrDash(app.StringValue(item["pod_uuid"])),
						app.StringValue(item["State"]),
						app.StringValue(item["Status"]),
						app.StringValue(item["hourly_cost"]),
						app.StringValue(item["machines_id"]),
						app.StringValue(item["offers_id"]),
						formatAccess(item),
						valueOrDash(app.StringValue(item["ssh_host"])),
						valueOrDash(app.StringValue(item["storage_volume_name"])),
					})
					continue
				}
				rows = append(rows, []string{
					app.StringValue(item["id"]),
					app.Truncate(firstNonEmpty(app.StringValue(item["altname"]), app.StringValue(item["Names"])), 28),
					valueOrDash(firstNonEmpty(app.StringValue(item["pod_type"]), strings.ToUpper(kind))),
					app.StringValue(item["State"]),
					app.StringValue(item["Status"]),
					app.StringValue(item["hourly_cost"]),
					app.StringValue(item["machines_id"]),
					app.StringValue(item["offers_id"]),
					formatAccess(item),
					valueOrDash(app.StringValue(item["storage_volume_name"])),
				})
			}
			if wide {
				return renderTableOrJSON(items, []string{"ID", "NAME", "TYPE", "POD_UUID", "STATE", "STATUS", "HOURLY", "MACHINE", "OFFER", "ACCESS", "SSH_HOST", "VOLUME"}, rows)
			}
			return renderTableOrJSON(items, []string{"ID", "NAME", "TYPE", "STATE", "STATUS", "HOURLY", "MACHINE", "OFFER", "ACCESS", "VOLUME"}, rows)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "gpu", "pod kind: gpu or cpu")
	cmd.Flags().BoolVar(&wide, "wide", false, "show additional pod columns")
	return cmd
}

func newPodsGetCmd() *cobra.Command {
	var kind string
	var podRef string
	cmd := &cobra.Command{
		Use:     "get",
		Short:   "Describe one GPU or CPU pod by UUID or numeric ID",
		Example: "  quickpod pods get --kind gpu --pod POD_UUID\n  quickpod pods get --kind cpu --pod 1234",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if strings.TrimSpace(podRef) == "" {
				return fmt.Errorf("--pod is required")
			}
			ctx := context.Background()
			endpoint := "/mypods"
			if kind == "cpu" {
				endpoint = "/mypods_cpu"
			}
			var items []map[string]any
			if err := getJSON(ctx, endpoint, true, &items); err != nil {
				return err
			}
			item, ok := findMapByAny(items, podRef, "pod_uuid", "id", "altname", "Names")
			if !ok {
				return fmt.Errorf("pod %q was not found in your %s pods", podRef, kind)
			}
			// The table is for reading on a screen: the pod's private key is
			// not printed there (pods ssh-key saves it). JSON output is whole.
			if runtimeConfig.Output != "json" && strings.TrimSpace(app.StringValue(item["ssh_private_key"])) != "" {
				shown := make(map[string]any, len(item))
				for key, value := range item {
					shown[key] = value
				}
				shown["ssh_private_key"] = "[hidden: use `pods ssh-key`]"
				item = shown
			}
			return renderTableOrJSON(item, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(item, "id", "pod_uuid", "altname", "Names", "pod_type", "State", "Status", "hourly_cost", "machines_id", "offers_id", "public_ipaddr", "open_port_start", "open_port_end", "ssh_host", "storage_volume_name", "created_at"))
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "gpu", "pod kind: gpu or cpu")
	cmd.Flags().StringVar(&podRef, "pod", "", "pod UUID, numeric ID, or current display name")
	return cmd
}

func newPodsHistoryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "history",
		Short:   "Show historical pod activity",
		Example: "  quickpod pods history\n  quickpod --output json pods history",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			ctx := context.Background()
			var items []map[string]any
			if err := getJSON(ctx, "/my_pods_history", true, &items); err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{
					app.StringValue(item["id"]),
					app.Truncate(firstNonEmpty(app.StringValue(item["altname"]), app.StringValue(item["Names"])), 28),
					valueOrDash(firstNonEmpty(app.StringValue(item["pod_type"]), app.StringValue(item["offers.0.offer_type"]))),
					app.StringValue(item["created_at"]),
					app.StringValue(item["hourly_cost"]),
					app.StringValue(item["pod_cost"]),
					app.StringValue(item["machines_id"]),
					app.StringValue(item["offers_id"]),
				})
			}
			return renderTableOrJSON(items, []string{"ID", "NAME", "TYPE", "CREATED", "HOURLY", "POD_COST", "MACHINE", "OFFER"}, rows)
		},
	}
	return cmd
}

func newPodsCreateCmd() *cobra.Command {
	var kind string
	var job bool
	var options podCreateOptions
	var volumePassphraseFile string
	var ttl string
	var wait bool
	var waitTimeout time.Duration

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a GPU or CPU pod or job, from a template or straight from an image",
		Long: "Create a GPU or CPU pod or job.\n\n" +
			"Give --template to start from a template, or --image to run a public container image\n" +
			"with its own entrypoint (no template needed). --port and --env work with either.\n" +
			"Environment values are sent as they are: spaces, quotes, $ and backslashes are fine;\n" +
			"a value cannot contain a line break.",
		Example: "  quickpod pods create --kind gpu --template TEMPLATE_UUID --offer 12345 --disk 50 --name trainer\n" +
			"  quickpod pods create --kind gpu --image ghcr.io/owner/image:tag --offer 12345 --disk 100 --port 8675/http -e HF_TOKEN=hf_xxx -e MODE=fast\n" +
			"  quickpod pods create --kind cpu --job --image owner/worker:latest --offer 987 --disk 20 --env-file ./worker.env",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			endpoint, err := podCreateEndpoint(kind, job)
			if err != nil {
				return err
			}
			ctx := context.Background()
			if options.VolumeID > 0 {
				// Check everything else first: the passphrase is asked for only
				// when the request would otherwise be sent.
				probe := options
				probe.VolumeKey = "probe"
				if _, err := buildPodCreateRequest(probe); err != nil {
					return err
				}
				key, err := volumeKeyForRequest(ctx, options.VolumeID, volumePassphraseFile)
				if err != nil {
					return err
				}
				options.VolumeKey = key
			}
			if options.StopAfterMinutes, err = parseTTL(ttl); err != nil {
				return err
			}
			requestBody, err := buildPodCreateRequest(options)
			if err != nil {
				return err
			}
			var response map[string]any
			if err := postJSON(ctx, endpoint, requestBody, true, &response); err != nil {
				return err
			}
			if wait {
				state, err := waitForPodState(ctx, kind, app.StringValue(response["pod_uuid"]), "running", waitTimeout)
				response["state"] = state
				if err != nil {
					_ = renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedKeyValueRows(flattenStopLimit(response), "status", "pod_uuid", "state", "stop_at", "stops_in_minutes"))
					return err
				}
			}
			response = flattenStopLimit(response)
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedKeyValueRows(response, "status", "message", "pod_uuid", "state", "stop_at", "stops_in_minutes", "spend_until_stop_usd", "template_uuid", "public_ipaddress", "public_ipaddr", "open_port_start", "open_port_end"))
		},
	}

	cmd.Flags().StringVar(&kind, "kind", "gpu", "pod kind: gpu or cpu")
	cmd.Flags().BoolVar(&job, "job", false, "create a job pod instead of an interactive pod")
	cmd.Flags().StringVar(&options.TemplateUUID, "template", "", "template UUID (or use --image)")
	cmd.Flags().StringVar(&options.Image, "image", "", "public container image to run without a template, e.g. ghcr.io/owner/image:tag")
	cmd.Flags().StringArrayVarP(&options.Ports, "port", "p", nil, "container port to publish, repeatable: 8080, 8080/http, 8080/udp or 8080:8080")
	cmd.Flags().StringArrayVarP(&options.Env, "env", "e", nil, "environment variable NAME=value, repeatable")
	cmd.Flags().StringArrayVar(&options.EnvFiles, "env-file", nil, "file of NAME=value lines, repeatable (# starts a comment)")
	cmd.Flags().IntVar(&options.OfferID, "offer", 0, "offer ID")
	cmd.Flags().StringVar(&options.DiskSize, "disk", "", "disk size in GB")
	cmd.Flags().StringVar(&options.DockerOptions, "docker-options", "", "extra docker options (-p a:b, -e NAME=value, -h, --shm-size)")
	cmd.Flags().StringVar(&options.AltName, "name", "", "friendly pod name")
	cmd.Flags().StringVar(&options.CouponCode, "coupon", "", "coupon code")
	cmd.Flags().IntVar(&options.VolumeID, "volume-id", 0, "network volume to attach (asks for its passphrase)")
	cmd.Flags().StringVar(&options.VolumeMountPath, "volume-mount-path", "", "where the volume appears in the pod (default "+volumeDefaultMountPath+")")
	cmd.Flags().StringVar(&volumePassphraseFile, "volume-passphrase-file", "", "file holding the volume passphrase (instead of the prompt or "+volumePassphraseEnv+")")
	cmd.Flags().StringVar(&ttl, "ttl", "", "stop the pod by itself after this long: 90m, 2h, 1d (10 minutes to 30 days)")
	cmd.Flags().Float64Var(&options.MaxSpendUSD, "max-spend", 0, "stop the pod before its running cost passes this many US dollars")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the pod runs")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", 10*time.Minute, "how long --wait waits")
	return cmd
}

func newPodsResetCmd() *cobra.Command {
	var kind string
	var podUUID string
	var templateUUID string
	var diskSize int
	var dockerOptions string
	var altName string
	var couponCode string

	cmd := &cobra.Command{
		Use:     "reset",
		Short:   "Reset a GPU or CPU pod with a new template payload",
		Example: "  quickpod pods reset --kind gpu --pod POD_UUID --template TEMPLATE_UUID --disk 80 --name retrained",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if podUUID == "" || templateUUID == "" || diskSize <= 0 {
				return fmt.Errorf("--pod, --template, and --disk are required")
			}
			ctx := context.Background()
			endpoint := "/update/resetpod"
			if kind == "cpu" {
				endpoint = "/update/resetpod_cpu"
			}
			requestBody := map[string]any{
				"pod_uuid":       podUUID,
				"template_uuid":  templateUUID,
				"disk_size":      diskSize,
				"docker_options": dockerOptions,
				"altname":        altName,
				"coupon_code":    couponCode,
			}
			var response map[string]any
			if err := postJSON(ctx, endpoint, requestBody, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedKeyValueRows(response, "status", "message", "pod_uuid"))
		},
	}

	cmd.Flags().StringVar(&kind, "kind", "gpu", "pod kind: gpu or cpu")
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	cmd.Flags().StringVar(&templateUUID, "template", "", "replacement template UUID")
	cmd.Flags().IntVar(&diskSize, "disk", 0, "disk size in GB")
	cmd.Flags().StringVar(&dockerOptions, "docker-options", "", "extra docker options")
	cmd.Flags().StringVar(&altName, "name", "", "friendly pod name")
	cmd.Flags().StringVar(&couponCode, "coupon", "", "coupon code")
	return cmd
}

func newPodLifecycleCmd(action string) *cobra.Command {
	var kind string
	var podUUID string
	var volumeID int
	var volumePassphraseFile string

	cmd := &cobra.Command{
		Use:     action,
		Short:   fmt.Sprintf("%s a GPU or CPU pod", action),
		Example: fmt.Sprintf("  quickpod pods %s --kind gpu --pod POD_UUID", action),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if podUUID == "" {
				return fmt.Errorf("--pod is required")
			}

			base := podsAPIPath(map[string]string{
				"start":   "startpod",
				"stop":    "stoppod",
				"restart": "restartpod",
				"destroy": "destroypod",
				"logs":    "podlogs",
			}[action])
			if kind == "cpu" {
				base += "_cpu"
			}

			query := url.Values{}
			query.Set("pod_uuid", podUUID)
			ctx := context.Background()
			var response map[string]any
			if action == "start" && volumeID > 0 {
				// A pod created with a network volume needs the volume's key at
				// every start. It travels in the body of a POST, never in a URL.
				key, err := volumeKeyForRequest(ctx, volumeID, volumePassphraseFile)
				if err != nil {
					return err
				}
				body := map[string]any{"pod_uuid": podUUID, "volume_id": volumeID, "volume_key": key}
				if err := postJSON(ctx, base, body, true, &response); err != nil {
					return err
				}
			} else if err := getJSONQuery(ctx, base, query, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedKeyValueRows(response, "message", "result", "pod_uuid", "logs"))
		},
	}

	cmd.Flags().StringVar(&kind, "kind", "gpu", "pod kind: gpu or cpu")
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	if action == "start" {
		cmd.Flags().IntVar(&volumeID, "volume-id", 0, "the pod's network volume: needed to start a pod that was created with one (asks for the passphrase)")
		cmd.Flags().StringVar(&volumePassphraseFile, "volume-passphrase-file", "", "file holding the volume passphrase (instead of the prompt or "+volumePassphraseEnv+")")
	}
	return cmd
}

func newPodsRenameCmd() *cobra.Command {
	var podID int
	var name string
	cmd := &cobra.Command{
		Use:     "rename",
		Short:   "Rename a pod by internal pod ID",
		Example: "  quickpod pods rename --pod-id 1234 --name trainer-prod",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if podID <= 0 || name == "" {
				return fmt.Errorf("--pod-id and --name are required")
			}
			ctx := context.Background()
			var response map[string]any
			if err := postJSON(ctx, "/update/renamepod", map[string]any{"podid": podID, "alt_name": name}, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, [][]string{{"result", app.StringValue(response["result"])}})
		},
	}
	cmd.Flags().IntVar(&podID, "pod-id", 0, "numeric pod ID")
	cmd.Flags().StringVar(&name, "name", "", "new pod display name")
	return cmd
}
