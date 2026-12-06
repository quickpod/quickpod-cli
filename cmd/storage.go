package cmd

import (
	"context"
	"fmt"
	"net/url"

	"github.com/spf13/cobra"

	"quickpod-cli/internal/app"
)

func newStorageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "storage",
		Short:   "List storage regions, storage servers and your volumes",
		Example: "  quickpod storage servers\n  quickpod storage volumes list\n  quickpod storage regions",
	}

	cmd.AddCommand(newStorageServersCmd())
	cmd.AddCommand(newStorageVolumesCmd())
	cmd.AddCommand(newStorageRegionsCmd())
	return cmd
}

func newStorageServersCmd() *cobra.Command {
	var wide bool
	cmd := &cobra.Command{
		Use:     "servers",
		Short:   "List active storage servers available to authenticated users",
		Example: "  quickpod storage servers\n  quickpod storage servers get --id 4\n  quickpod --output json storage servers",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStorageServersList(wide)
		},
	}
	cmd.Flags().BoolVar(&wide, "wide", false, "show additional storage server columns")
	cmd.AddCommand(newStorageServersListCmd())
	cmd.AddCommand(newStorageServersGetCmd())
	return cmd
}

func newStorageServersListCmd() *cobra.Command {
	var wide bool
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List active storage servers available to authenticated users",
		Example: "  quickpod storage servers list\n  quickpod storage servers list --wide",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStorageServersList(wide)
		},
	}
	cmd.Flags().BoolVar(&wide, "wide", false, "show additional storage server columns")
	return cmd
}

func runStorageServersList(wide bool) error {
	if err := requireAuth(); err != nil {
		return err
	}
	ctx := context.Background()
	var items []map[string]any
	if err := getJSON(ctx, "/update/storage_servers", true, &items); err != nil {
		return err
	}
	if wide {
		return renderTableOrJSON(items, []string{"ID", "HOSTNAME", "LOCATION", "STATUS", "AVAILABLE", "TOTAL", "NFS", "RATE/TB/H", "MOUNT_ROOT", "PUBLIC_IP"}, genericRows(items, "id", "hostname", "location", "status", "available_storage", "total_storage_size", "nfs_port", "per_tb_hourly_rate", "mount_root", "public_ipaddr"))
	}
	return renderTableOrJSON(items, []string{"ID", "HOSTNAME", "LOCATION", "STATUS", "AVAILABLE", "TOTAL", "NFS", "RATE/TB/H"}, genericRows(items, "id", "hostname", "location", "status", "available_storage", "total_storage_size", "nfs_port", "per_tb_hourly_rate"))
}

func newStorageServersGetCmd() *cobra.Command {
	var serverID int
	cmd := &cobra.Command{
		Use:     "get",
		Short:   "Get one storage server by ID",
		Example: "  quickpod storage servers get --id 4",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if serverID <= 0 {
				return fmt.Errorf("--id is required")
			}
			ctx := context.Background()
			var response map[string]any
			if err := getJSON(ctx, fmt.Sprintf("/update/storage_servers/%d", serverID), true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "id", "hostname", "location", "status", "available_storage", "total_storage_size", "nfs_port", "per_tb_hourly_rate", "mount_root", "public_ipaddr"))
		},
	}
	cmd.Flags().IntVar(&serverID, "id", 0, "storage server ID")
	return cmd
}

func newStorageVolumesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "volumes",
		Short: "Manage user NFS volumes",
	}
	cmd.AddCommand(newStorageVolumesListCmd())
	cmd.AddCommand(newStorageVolumesGetCmd())
	cmd.AddCommand(newStorageVolumesCreateCmd())
	cmd.AddCommand(newStorageVolumesDeleteCmd())
	return cmd
}

func newStorageVolumesListCmd() *cobra.Command {
	var wide bool
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List your volumes",
		Example: "  quickpod storage volumes list\n  quickpod storage volumes list --wide\n  quickpod --output json storage volumes list",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			ctx := context.Background()
			var items []map[string]any
			if err := getJSON(ctx, "/update/user_volumes", true, &items); err != nil {
				return err
			}
			if wide {
				return renderTableOrJSON(items, []string{"ID", "NAME", "SIZE_GB", "STATUS", "SERVER", "MOUNT", "DOCKER_VOLUME", "RATE/H", "NFS_OPTIONS", "ALLOWED_HOSTS"}, genericRows(items, "id", "volume_name", "allocated_size_gb", "status", "storage_server_id", "mount_server", "docker_volume", "hourly_rate", "nfs_options", "allowed_hosts"))
			}
			return renderTableOrJSON(items, []string{"ID", "NAME", "SIZE_GB", "STATUS", "SERVER", "MOUNT", "DOCKER_VOLUME", "RATE/H"}, genericRows(items, "id", "volume_name", "allocated_size_gb", "status", "storage_server_id", "mount_server", "docker_volume", "hourly_rate"))
		},
	}
	cmd.Flags().BoolVar(&wide, "wide", false, "show additional volume columns")
	return cmd
}

func newStorageVolumesGetCmd() *cobra.Command {
	var volumeID int
	cmd := &cobra.Command{
		Use:     "get",
		Short:   "Get one volume by ID",
		Example: "  quickpod storage volumes get --id 42",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if volumeID <= 0 {
				return fmt.Errorf("--id is required")
			}
			ctx := context.Background()
			var response map[string]any
			if err := getJSON(ctx, fmt.Sprintf("/update/user_volumes/%d", volumeID), true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "id", "volume_name", "allocated_size_gb", "status", "storage_server_id", "mount_server", "docker_volume", "hourly_rate", "nfs_options", "allowed_hosts"))
		},
	}
	cmd.Flags().IntVar(&volumeID, "id", 0, "volume ID")
	return cmd
}

func newStorageVolumesCreateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Not available in the CLI: create volumes in the console",
		Long: "Network volumes are encrypted with a passphrase that never leaves your browser: the\n" +
			"console derives the key and sends only its wrapped form. The CLI cannot do that yet,\n" +
			"so volumes are created in the console (Storage). `quickpod storage regions` shows where\n" +
			"a volume can be created; `quickpod storage volumes list` shows your volumes.",
		// The old --server-id / --allowed-host / --nfs-options flags are still
		// accepted so that an old script gets this explanation, not a flag error.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(cmd *cobra.Command, args []string) error {
			return fmt.Errorf("volumes are created in the console (https://console.quickpod.io, Storage): they are encrypted with a passphrase the CLI cannot handle yet. See `quickpod storage regions` for the available regions")
		},
	}
	return cmd
}

func newStorageRegionsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "regions",
		Short:   "List the regions network volumes can be created in",
		Example: "  quickpod storage regions",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			ctx := context.Background()
			var response map[string]any
			if err := getJSON(ctx, "/update/storage_regions", true, &response); err != nil {
				return err
			}
			suggested := app.StringValue(response["suggested"])
			rows := [][]string{}
			if regions, ok := response["regions"].([]any); ok {
				for _, entry := range regions {
					region, ok := entry.(map[string]any)
					if !ok {
						continue
					}
					name := app.StringValue(region["name"])
					rows = append(rows, []string{
						name,
						app.StringValue(region["label"]),
						boolString(app.BoolValue(region["available"])),
						boolString(name != "" && name == suggested),
						app.StringValue(region["description"]),
					})
				}
			}
			return renderTableOrJSON(response, []string{"REGION", "NAME", "AVAILABLE", "SUGGESTED", "DESCRIPTION"}, rows)
		},
	}
	return cmd
}

func newStorageVolumesDeleteCmd() *cobra.Command {
	var volumeID int
	cmd := &cobra.Command{
		Use:     "delete",
		Short:   "Delete a user volume",
		Example: "  quickpod storage volumes delete --id 42",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if volumeID <= 0 {
				return fmt.Errorf("--id is required")
			}
			ctx := context.Background()
			var response map[string]any
			if err := deleteJSON(ctx, fmt.Sprintf("/update/user_volumes/%d", volumeID), url.Values{}, true, &response); err != nil {
				return err
			}
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedKeyValueRows(response, "id", "status", "volume_name"))
		},
	}
	cmd.Flags().IntVar(&volumeID, "id", 0, "volume ID")
	return cmd
}
