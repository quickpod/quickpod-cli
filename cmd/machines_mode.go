package cmd

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Machine mode and host pause (Windows hosts, 2026-12).
//
// rent-mode: "interruptible" (interruptible pods only; the host can pause at
// any time) or "on_demand" (rentals and interruptible pods).
// pause: the host is using the PC; interruptible pods are stopped and no new
// jobs start until the pause ends. Rentals are never touched.
// pause-settings: when the Windows agent pauses and resumes by itself.

func machineIDQuery(machineID int) url.Values {
	return url.Values{"machine_id": []string{strconv.Itoa(machineID)}}
}

func newMachinesRentModeCmd() *cobra.Command {
	var machineID int
	var set string
	cmd := &cobra.Command{
		Use:   "rent-mode",
		Short: "Show or set a machine's mode: interruptible or on_demand (Windows machines)",
		Long: "Show or set how a machine is rented.\n\n" +
			"  interruptible  interruptible pods only; you can pause the machine at any time\n" +
			"  on_demand      rentals and interruptible pods\n\n" +
			"Without --set the current mode is shown. The mode can be chosen on Windows machines only for now.",
		Example: "  quickpod machines rent-mode --machine-id 15501\n  quickpod machines rent-mode --machine-id 15501 --set interruptible",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if machineID <= 0 {
				return fmt.Errorf("--machine-id is required")
			}
			ctx := context.Background()
			var response map[string]any
			if strings.TrimSpace(set) == "" {
				if err := getJSONQuery(ctx, "/update/machine_rent_mode", machineIDQuery(machineID), true, &response); err != nil {
					return err
				}
			} else {
				mode := strings.ToLower(strings.TrimSpace(set))
				mode = strings.ReplaceAll(mode, "-", "_")
				if mode != "interruptible" && mode != "on_demand" {
					return fmt.Errorf("--set must be interruptible or on_demand")
				}
				if err := postJSON(ctx, "/update/machine_rent_mode", map[string]any{"machine_id": machineID, "rent_mode": mode}, true, &response); err != nil {
					return err
				}
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "machine_id", "rent_mode", "can_choose_interruptible", "offered", "agent_version"))
		},
	}
	cmd.Flags().IntVar(&machineID, "machine-id", 0, "machine ID")
	cmd.Flags().StringVar(&set, "set", "", "new mode: interruptible or on_demand")
	return cmd
}

func newMachinesPauseCmd() *cobra.Command {
	var machineID int
	var mode string
	var minutes int
	var reason string
	var resume bool
	cmd := &cobra.Command{
		Use:   "pause",
		Short: "Show, set or end a machine's pause (stops interruptible pods while you use the PC)",
		Long: "Pause a machine you are using. Interruptible pods are stopped and no new jobs start\n" +
			"until the pause ends; rentals are never touched.\n\n" +
			"  --mode until_idle   the agent resumes after the PC has been idle\n" +
			"  --mode until_time   resume after --minutes (1-10080)\n" +
			"  --mode indefinite   until you resume\n\n" +
			"Without --mode or --resume the current state is shown.",
		Example: "  quickpod machines pause --machine-id 15501\n  quickpod machines pause --machine-id 15501 --mode until_time --minutes 90\n  quickpod machines pause --machine-id 15501 --resume",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if machineID <= 0 {
				return fmt.Errorf("--machine-id is required")
			}
			if resume && strings.TrimSpace(mode) != "" {
				return fmt.Errorf("use --mode or --resume, not both")
			}
			ctx := context.Background()
			var response map[string]any
			switch {
			case resume:
				if err := deleteJSON(ctx, "/update/machine_pause", machineIDQuery(machineID), true, &response); err != nil {
					return err
				}
			case strings.TrimSpace(mode) != "":
				body, err := buildMachinePauseRequest(machineID, mode, minutes, cmd.Flags().Changed("minutes"), reason)
				if err != nil {
					return err
				}
				if err := postJSON(ctx, "/update/machine_pause", body, true, &response); err != nil {
					return err
				}
			default:
				if err := getJSONQuery(ctx, "/update/machine_pause", machineIDQuery(machineID), true, &response); err != nil {
					return err
				}
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "machine_id", "paused", "hold", "paused_pods", "settings"))
		},
	}
	cmd.Flags().IntVar(&machineID, "machine-id", 0, "machine ID")
	cmd.Flags().StringVar(&mode, "mode", "", "pause now: until_idle, until_time or indefinite")
	cmd.Flags().IntVar(&minutes, "minutes", 0, "length of an until_time pause in minutes (1-10080)")
	cmd.Flags().StringVar(&reason, "reason", "", "optional note shown with the pause")
	cmd.Flags().BoolVar(&resume, "resume", false, "end the pause")
	return cmd
}

func buildMachinePauseRequest(machineID int, mode string, minutes int, minutesSet bool, reason string) (map[string]any, error) {
	normalized := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(mode)), "-", "_")
	body := map[string]any{"machine_id": machineID, "mode": normalized}
	switch normalized {
	case "until_idle", "indefinite":
		if minutesSet {
			return nil, fmt.Errorf("--minutes only goes with --mode until_time")
		}
	case "until_time":
		if !minutesSet || minutes < 1 || minutes > 10080 {
			return nil, fmt.Errorf("--mode until_time needs --minutes between 1 and 10080")
		}
		body["minutes"] = minutes
	default:
		return nil, fmt.Errorf("--mode must be until_idle, until_time or indefinite")
	}
	if strings.TrimSpace(reason) != "" {
		body["reason"] = strings.TrimSpace(reason)
	}
	return body, nil
}

func newMachinesPauseSettingsCmd() *cobra.Command {
	var machineID int
	var resumeIdleMinutes int
	var pauseOnInput, pauseOnApps, pauseOnGPUUse string
	var schedule, timezone string
	cmd := &cobra.Command{
		Use:   "pause-settings",
		Short: "Show or change when the Windows agent pauses and resumes a machine by itself",
		Long: "Auto-pause settings of a machine. Without a setting flag the current settings are shown;\n" +
			"with one or more, only those settings change.\n\n" +
			"  --schedule is \"\" (no schedule) or 168 letters, Monday 00:00 to Sunday 23:00 in --timezone:\n" +
			"  'a' = automatic, 'p' = paused.",
		Example: "  quickpod machines pause-settings --machine-id 15501\n  quickpod machines pause-settings --machine-id 15501 --resume-idle-minutes 10 --pause-on-apps false",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if machineID <= 0 {
				return fmt.Errorf("--machine-id is required")
			}
			body := map[string]any{"machine_id": machineID}
			flags := cmd.Flags()
			if flags.Changed("resume-idle-minutes") {
				if resumeIdleMinutes < 1 || resumeIdleMinutes > 120 {
					return fmt.Errorf("--resume-idle-minutes must be between 1 and 120")
				}
				body["resume_idle_minutes"] = resumeIdleMinutes
			}
			for flag, field := range map[string]string{"pause-on-input": "pause_on_input", "pause-on-apps": "pause_on_apps", "pause-on-gpu-use": "pause_on_gpu_use"} {
				if !flags.Changed(flag) {
					continue
				}
				raw, _ := flags.GetString(flag)
				value, err := parseBoolArg(flag, raw)
				if err != nil {
					return err
				}
				body[field] = value
			}
			if flags.Changed("schedule") {
				if schedule != "" && (len(schedule) != 168 || strings.Trim(schedule, "ap") != "") {
					return fmt.Errorf("--schedule must be empty or 168 letters of 'a' (automatic) and 'p' (paused)")
				}
				body["schedule"] = schedule
			}
			if flags.Changed("timezone") {
				body["timezone"] = strings.TrimSpace(timezone)
			}
			ctx := context.Background()
			var response map[string]any
			if len(body) == 1 {
				if err := getJSONQuery(ctx, "/update/machine_pause_settings", machineIDQuery(machineID), true, &response); err != nil {
					return err
				}
			} else if err := postJSON(ctx, "/update/machine_pause_settings", body, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "machine_id", "resume_idle_minutes", "pause_on_input", "pause_on_apps", "pause_on_gpu_use", "schedule", "timezone", "updated_at", "updated_by"))
		},
	}
	cmd.Flags().IntVar(&machineID, "machine-id", 0, "machine ID")
	cmd.Flags().IntVar(&resumeIdleMinutes, "resume-idle-minutes", 0, "resume after the PC has been idle this long (1-120)")
	cmd.Flags().StringVar(&pauseOnInput, "pause-on-input", "", "pause on keyboard or mouse use: true or false")
	cmd.Flags().StringVar(&pauseOnApps, "pause-on-apps", "", "pause while chosen apps run: true or false")
	cmd.Flags().StringVar(&pauseOnGPUUse, "pause-on-gpu-use", "", "pause while your own programs use the GPU: true or false")
	cmd.Flags().StringVar(&schedule, "schedule", "", "weekly schedule: empty, or 168 letters of 'a' and 'p'")
	cmd.Flags().StringVar(&timezone, "timezone", "", "IANA time zone the schedule is read in, e.g. Europe/Berlin")
	return cmd
}
