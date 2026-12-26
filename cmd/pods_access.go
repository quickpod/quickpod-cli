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

// Pod access: a pod's ports are private by default.
//
//	access show     the pod's ports, the addresses allowed to reach them, the SSH line
//	access allow    let one address reach the pod's direct ports (SSH, SFTP, raw TCP) for a while
//	access revoke   take an address (or all) off the list
//	access public   make one port public, or private again
//	access link     a short-lived signed HTTPS link for one container port
//	ssh-key         the pod's own SSH private key

func newPodsAccessCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "access",
		Short: "Show and change who can reach a pod's ports (private by default)",
		Long: "A pod's ports are private by default. Allow your address to use SSH, SFTP or raw TCP,\n" +
			"make a single port public, or get a signed HTTPS link for a web port.",
		Example: "  quickpod pods access show --pod POD_UUID\n" +
			"  quickpod pods access allow --pod POD_UUID                 # the address this request comes from\n" +
			"  quickpod pods access allow --pod POD_UUID --address 203.0.113.7 --hours 8 --note office\n" +
			"  quickpod pods access revoke --pod POD_UUID --address all\n" +
			"  quickpod pods access public --pod POD_UUID --port 46557\n" +
			"  quickpod pods access link --pod POD_UUID --port 8080       # the port inside the pod",
	}
	cmd.AddCommand(newPodsAccessShowCmd())
	cmd.AddCommand(newPodsAccessAllowCmd())
	cmd.AddCommand(newPodsAccessRevokeCmd())
	cmd.AddCommand(newPodsAccessPublicCmd())
	cmd.AddCommand(newPodsAccessLinkCmd())
	return cmd
}

func requirePod(podUUID string) error {
	if err := requireAuth(); err != nil {
		return err
	}
	if strings.TrimSpace(podUUID) == "" {
		return fmt.Errorf("--pod is required (the pod's UUID)")
	}
	return nil
}

func newPodsAccessShowCmd() *cobra.Command {
	var podUUID string
	cmd := &cobra.Command{
		Use:     "show",
		Short:   "Show a pod's ports, allowed addresses and SSH line",
		Example: "  quickpod pods access show --pod POD_UUID\n  quickpod -o json pods access show --pod POD_UUID",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requirePod(podUUID); err != nil {
				return err
			}
			var response map[string]any
			if err := getJSONQuery(context.Background(), "/update/pod_ports", url.Values{"pod_uuid": []string{strings.TrimSpace(podUUID)}}, true, &response); err != nil {
				return err
			}
			if runtimeConfig.Output == "json" {
				return renderTableOrJSON(response, nil, nil)
			}
			return renderTableOrJSON(response, []string{"WHAT", "VALUE", "DETAIL"}, podAccessRows(response))
		},
	}
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	return cmd
}

// podAccessRows lays the status out as one table: the pod, its ports, the
// allowed addresses and how to open an SSH session.
func podAccessRows(response map[string]any) [][]string {
	rows := [][]string{
		{"pod", app.StringValue(response["pod_uuid"]), app.StringValue(response["state"])},
		{"your address", valueOrDash(app.StringValue(response["your_address"])), "ports are " + valueOrDash(app.StringValue(response["default"])) + " by default"},
	}
	if ports, ok := response["ports"].([]any); ok {
		for _, entry := range ports {
			port, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			detail := app.StringValue(port["purpose"])
			if container := app.StringValue(port["container_port"]); container != "" && container != "0" {
				detail += " (container port " + container + ")"
			}
			visibility := "private"
			if app.BoolValue(port["public"]) {
				visibility = "public"
			}
			rows = append(rows, []string{"port " + app.StringValue(port["port"]), visibility, strings.TrimSpace(detail)})
		}
	}
	addresses, _ := response["allowed_addresses"].([]any)
	if len(addresses) == 0 {
		rows = append(rows, []string{"allowed", "-", "no address is allowed"})
	}
	for _, entry := range addresses {
		address, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		detail := "until " + valueOrDash(app.StringValue(address["expires_at"]))
		if note := app.StringValue(address["note"]); note != "" {
			detail += "; " + note
		}
		rows = append(rows, []string{"allowed", app.StringValue(address["address"]), detail})
	}
	if ssh, ok := response["ssh"].(map[string]any); ok {
		detail := "closed to your address: run `pods access allow` first"
		if app.BoolValue(ssh["open_from_your_address"]) {
			detail = "open from your address"
		}
		rows = append(rows, []string{"ssh", app.StringValue(ssh["command"]), detail})
	}
	return rows
}

func newPodsAccessAllowCmd() *cobra.Command {
	var podUUID, address, note string
	var hours int
	cmd := &cobra.Command{
		Use:   "allow",
		Short: "Let one address reach the pod's direct ports (SSH, SFTP, raw TCP) for a limited time",
		Long: "Allow one public IPv4 or IPv6 address (not a network). Without --address it is the address\n" +
			"this request comes from. --hours is how long it stays allowed; left out, the platform's default.",
		Example: "  quickpod pods access allow --pod POD_UUID\n  quickpod pods access allow --pod POD_UUID --address 203.0.113.7 --hours 8 --note office",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requirePod(podUUID); err != nil {
				return err
			}
			if hours < 0 {
				return fmt.Errorf("--hours cannot be negative")
			}
			body := map[string]any{"pod_uuid": strings.TrimSpace(podUUID), "address": strings.TrimSpace(address)}
			if hours > 0 {
				body["hours"] = hours
			}
			if strings.TrimSpace(note) != "" {
				body["note"] = strings.TrimSpace(note)
			}
			var response map[string]any
			if err := postJSON(context.Background(), "/update/pod_ports/allow", body, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "result", "address", "expires_at", "applied"))
		},
	}
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	cmd.Flags().StringVar(&address, "address", "", "address to allow; default: the address this request comes from")
	cmd.Flags().IntVar(&hours, "hours", 0, "how long the address stays allowed")
	cmd.Flags().StringVar(&note, "note", "", "a label for this address, e.g. office")
	return cmd
}

func newPodsAccessRevokeCmd() *cobra.Command {
	var podUUID, address string
	cmd := &cobra.Command{
		Use:     "revoke",
		Short:   "Remove an allowed address from a pod, or all of them",
		Example: "  quickpod pods access revoke --pod POD_UUID --address 203.0.113.7\n  quickpod pods access revoke --pod POD_UUID --address all",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requirePod(podUUID); err != nil {
				return err
			}
			if strings.TrimSpace(address) == "" {
				return fmt.Errorf("--address is required: one address, or \"all\"")
			}
			var response map[string]any
			if err := postJSON(context.Background(), "/update/pod_ports/revoke", map[string]any{"pod_uuid": strings.TrimSpace(podUUID), "address": strings.TrimSpace(address)}, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "result", "removed", "applied"))
		},
	}
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	cmd.Flags().StringVar(&address, "address", "", "the address to remove, or \"all\"")
	return cmd
}

func newPodsAccessPublicCmd() *cobra.Command {
	var podUUID string
	var port int
	var off bool
	cmd := &cobra.Command{
		Use:   "public",
		Short: "Make one of a pod's ports public, or private again with --off",
		Long: "--port is the pod's public port number, as `pods access show` lists it (not the port\n" +
			"inside the container). A public port is reachable from any address.",
		Example: "  quickpod pods access public --pod POD_UUID --port 46557\n  quickpod pods access public --pod POD_UUID --port 46557 --off",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requirePod(podUUID); err != nil {
				return err
			}
			if port < 1 || port > 65535 {
				return fmt.Errorf("--port is required: the pod's public port number from `pods access show`")
			}
			var response map[string]any
			if err := postJSON(context.Background(), "/update/pod_ports/public", map[string]any{"pod_uuid": strings.TrimSpace(podUUID), "port": port, "public": !off}, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "result", "port", "public", "applied"))
		},
	}
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	cmd.Flags().IntVar(&port, "port", 0, "the pod's public port number")
	cmd.Flags().BoolVar(&off, "off", false, "make the port private again")
	return cmd
}

func newPodsAccessLinkCmd() *cobra.Command {
	var podUUID string
	var port int
	cmd := &cobra.Command{
		Use:     "link",
		Short:   "Get a signed HTTPS link for one of a pod's web ports",
		Long:    "The link opens the port over HTTPS without making it public. It is valid for about a minute:\nopen it straight away, and ask for a new one when needed.\n--port is the port inside the pod (the container port, e.g. 8080), not its public port number.",
		Example: "  quickpod pods access link --pod POD_UUID --port 8080",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requirePod(podUUID); err != nil {
				return err
			}
			if port < 1 || port > 65535 {
				return fmt.Errorf("--port is required: the port inside the pod (container port), e.g. 8080")
			}
			var response map[string]any
			if err := postJSON(context.Background(), "/update/pod_ports/link", map[string]any{"pod_uuid": strings.TrimSpace(podUUID), "port": port}, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "url", "expires_in_seconds"))
		},
	}
	cmd.Flags().StringVar(&podUUID, "pod", "", "pod UUID")
	cmd.Flags().IntVar(&port, "port", 0, "the port inside the pod (container port)")
	return cmd
}

func newPodsSSHKeyCmd() *cobra.Command {
	var kind, podRef, out string
	var force bool
	cmd := &cobra.Command{
		Use:   "ssh-key",
		Short: "Save or print the pod's own SSH private key",
		Long: "Every pod has its own SSH key pair; this is the private key the console's Connect dialog shows.\n" +
			"With --out it is written to a file only you can read (mode 0600). Without --out it is printed,\n" +
			"so redirect it with care. Use it with the SSH line from `pods access show`:\n\n" +
			"  quickpod pods ssh-key --pod POD_UUID --out ~/.ssh/pod.pem\n" +
			"  quickpod pods access allow --pod POD_UUID\n" +
			"  ssh -i ~/.ssh/pod.pem -p PORT user@HOST",
		Example: "  quickpod pods ssh-key --kind gpu --pod POD_UUID --out ~/.ssh/pod.pem",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if strings.TrimSpace(podRef) == "" {
				return fmt.Errorf("--pod is required")
			}
			endpoint := "/mypods"
			if kind == "cpu" {
				endpoint = "/mypods_cpu"
			}
			var items []map[string]any
			if err := getJSON(context.Background(), endpoint, true, &items); err != nil {
				return err
			}
			item, ok := findMapByAny(items, podRef, "pod_uuid", "id", "altname", "Names")
			if !ok {
				other := "cpu"
				if kind == "cpu" {
					other = "gpu"
				}
				return fmt.Errorf("pod %q was not found in your %s pods (try --kind %s)", podRef, kind, other)
			}
			key := app.StringValue(item["ssh_private_key"])
			if strings.TrimSpace(key) == "" {
				return fmt.Errorf("this pod has no SSH private key to give (it may still be starting, or it uses only the keys saved on your account)")
			}
			if !strings.HasSuffix(key, "\n") {
				key += "\n"
			}
			if strings.TrimSpace(out) == "" {
				_, err := fmt.Fprint(os.Stdout, key)
				return err
			}
			return writePrivateKeyFile(out, key, force)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "gpu", "pod kind: gpu or cpu")
	cmd.Flags().StringVar(&podRef, "pod", "", "pod UUID, numeric ID, or current display name")
	cmd.Flags().StringVar(&out, "out", "", "file to write the key to (mode 0600)")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite --out if it exists")
	return cmd
}

// writePrivateKeyFile writes key to path with mode 0600. An existing file is
// kept unless force is set; nothing is ever written with wider permissions.
func writePrivateKeyFile(path, key string, force bool) error {
	if app.BrowserBuild {
		return fmt.Errorf("--out is not available in the console terminal (it has no files); without --out the key is printed")
	}
	path = expandHome(path)
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	file, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%s exists; use --force to overwrite it", path)
		}
		return err
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.WriteString(key); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Private key written to %s (mode 0600)\n", path)
	return nil
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + strings.TrimPrefix(path, "~")
		}
	}
	return path
}
