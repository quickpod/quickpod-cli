package cmd

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
)

// upOffer is the part of an offer `up` chooses by.
type upOffer struct {
	ID     int
	Model  string
	Units  int
	Hourly float64
	VRAMGB float64
	Disk   float64
	Raw    map[string]any
}

type upFilter struct {
	Model     string
	MaxHourly float64
	MinVRAM   float64
	MinUnits  int
	MinDisk   float64
}

// chooseOffer returns the cheapest offer that passes the filter.
func chooseOffer(items []map[string]any, f upFilter) (upOffer, int, bool) {
	matched := []upOffer{}
	model := strings.ToLower(strings.TrimSpace(f.Model))
	for _, item := range items {
		offer := upOffer{
			ID:     int(app.FloatValue(item["id"])),
			Model:  app.StringValue(item["gpu_type"]),
			Units:  int(app.FloatValue(item["num_gpus"])),
			Hourly: app.FloatValue(item["hourly_cost"]),
			VRAMGB: app.FloatValue(item["gpu_vram"]) / 1024,
			Disk:   app.FloatValue(item["max_disk_size"]),
			Raw:    item,
		}
		switch {
		case offer.ID <= 0:
		case model != "" && !strings.Contains(strings.ToLower(offer.Model), model):
		case f.MaxHourly > 0 && offer.Hourly > f.MaxHourly:
		case f.MinVRAM > 0 && offer.VRAMGB < f.MinVRAM:
		case f.MinUnits > 0 && offer.Units < f.MinUnits:
		case f.MinDisk > 0 && offer.Disk < f.MinDisk:
		default:
			matched = append(matched, offer)
		}
	}
	if len(matched) == 0 {
		return upOffer{}, 0, false
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Hourly != matched[j].Hourly {
			return matched[i].Hourly < matched[j].Hourly
		}
		return matched[i].ID < matched[j].ID
	})
	return matched[0], len(matched), true
}

func newUpCmd() *cobra.Command {
	var kind, ttl string
	var job, noLimit, dryRun, noWait bool
	var filter upFilter
	var options podCreateOptions
	var disk int
	var waitTimeout time.Duration

	cmd := &cobra.Command{
		Use:   "up",
		Short: "Rent the cheapest matching machine and start a pod on it, in one step",
		Long: "Finds the cheapest offer that matches (--gpu, --max-hourly, --min-vram, --gpus), creates a pod on it\n" +
			"from a template or an image, and waits until it runs.\n\n" +
			"The pod gets a stop limit: it stops by itself after --ttl (default 1h), or before --max-spend is\n" +
			"reached, whichever comes first. Use --no-limit for a pod that runs until you stop it.\n" +
			"A stopped pod still costs storage until it is destroyed ('quickpod pods destroy').",
		Example: "  quickpod up --gpu 4090 --image ghcr.io/owner/image:tag --disk 50 --ttl 2h --max-spend 3\n" +
			"  quickpod up --gpu A4000 --max-hourly 0.2 --template TEMPLATE_UUID --port 8888/http\n" +
			"  quickpod up --kind cpu --gpus 4 --image owner/worker:latest --job --ttl 30m\n" +
			"  quickpod up --gpu 5090 --image owner/app:1 --dry-run -o json",
		RunE: func(cmd *cobra.Command, args []string) error {
			kind = strings.ToLower(strings.TrimSpace(kind))
			if kind != "gpu" && kind != "cpu" {
				return fmt.Errorf("--kind must be gpu or cpu")
			}
			if disk <= 0 {
				return fmt.Errorf("--disk must be positive")
			}
			minutes, err := parseTTL(ttl)
			if err != nil {
				return err
			}
			if noLimit {
				if cmd.Flags().Changed("ttl") || options.MaxSpendUSD > 0 {
					return fmt.Errorf("--no-limit goes without --ttl and --max-spend")
				}
				minutes = 0
			}
			options.StopAfterMinutes = minutes
			options.DiskSize = fmt.Sprintf("%d", disk)
			filter.MinDisk = float64(disk)

			ctx := context.Background()
			if options.OfferID == 0 {
				endpoint := "/rentable"
				if kind == "cpu" {
					endpoint = "/rentable_cpu"
				}
				var items []map[string]any
				if err := getJSON(ctx, endpoint, false, &items); err != nil {
					return err
				}
				offer, matching, ok := chooseOffer(items, filter)
				if !ok {
					return fmt.Errorf("no %s offer matches now; loosen --gpu, --max-hourly, --min-vram or --gpus (see 'quickpod search %s')", kind, kind)
				}
				options.OfferID = offer.ID
				fmt.Fprintf(cmd.ErrOrStderr(), "offer %d: %dX %s at $%.3f/h (cheapest of %d matching)\n", offer.ID, offer.Units, offer.Model, offer.Hourly, matching)
			}
			// Check the request before anything is rented.
			requestBody, err := buildPodCreateRequest(options)
			if err != nil {
				return err
			}
			if dryRun {
				plan := map[string]any{"would_create": requestBody, "kind": kind, "job": job}
				return renderTableOrJSON(plan, []string{"KEY", "VALUE"}, orderedKeyValueRows(requestBody, "offers_id", "template_uuid", "image", "disk_size", "stop_after_minutes", "max_spend_usd"))
			}
			if err := requireAuth(); err != nil {
				return err
			}
			endpoint, err := podCreateEndpoint(kind, job)
			if err != nil {
				return err
			}
			var response map[string]any
			if err := postJSON(ctx, endpoint, requestBody, true, &response); err != nil {
				return err
			}
			response["offer_id"] = options.OfferID
			var waitErr error
			if !noWait {
				fmt.Fprintln(cmd.ErrOrStderr(), "waiting for the pod to run ...")
				response["state"], waitErr = waitForPodState(ctx, kind, app.StringValue(response["pod_uuid"]), "running", waitTimeout)
			}
			response = flattenStopLimit(response)
			if err := renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedKeyValueRows(response, "status", "pod_uuid", "state", "offer_id", "public_ipaddress", "open_port_start", "open_port_end", "stop_at", "stops_in_minutes", "spend_until_stop_usd", "stop_limit_error")); err != nil {
				return err
			}
			return waitErr
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "gpu", "gpu or cpu")
	cmd.Flags().StringVar(&filter.Model, "gpu", "", "part of the GPU (or CPU) model name, e.g. 4090")
	cmd.Flags().Float64Var(&filter.MaxHourly, "max-hourly", 0, "highest price per hour in US dollars")
	cmd.Flags().Float64Var(&filter.MinVRAM, "min-vram", 0, "lowest GPU memory per GPU in GB")
	cmd.Flags().IntVar(&filter.MinUnits, "gpus", 0, "lowest number of GPUs (for cpu: vCPUs)")
	cmd.Flags().IntVar(&options.OfferID, "offer", 0, "rent this offer instead of searching")
	cmd.Flags().StringVar(&options.TemplateUUID, "template", "", "template UUID (or use --image)")
	cmd.Flags().StringVar(&options.Image, "image", "", "public container image, e.g. ghcr.io/owner/image:tag")
	cmd.Flags().IntVar(&disk, "disk", 20, "disk size in GB")
	cmd.Flags().StringVar(&options.AltName, "name", "", "friendly pod name")
	cmd.Flags().StringArrayVarP(&options.Ports, "port", "p", nil, "container port to publish, repeatable: 8080, 8080/http")
	cmd.Flags().StringArrayVarP(&options.Env, "env", "e", nil, "environment variable NAME=value, repeatable")
	cmd.Flags().StringArrayVar(&options.EnvFiles, "env-file", nil, "file of NAME=value lines, repeatable")
	cmd.Flags().BoolVar(&job, "job", false, "run as a job (interruptible offers)")
	cmd.Flags().StringVar(&ttl, "ttl", "1h", "stop the pod by itself after this long: 90m, 2h, 1d")
	cmd.Flags().Float64Var(&options.MaxSpendUSD, "max-spend", 0, "stop the pod before its running cost passes this many US dollars")
	cmd.Flags().BoolVar(&noLimit, "no-limit", false, "no stop limit: the pod runs until you stop it")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the offer and the request, rent nothing")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "return as soon as the pod is created")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", 10*time.Minute, "how long to wait for the pod to run")
	return cmd
}
