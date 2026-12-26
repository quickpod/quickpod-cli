package cmd

import (
	"fmt"
	"strings"

	"quickpod-cli/internal/app"
)

// podCreateOptions is what `pods create` takes from its flags.
type podCreateOptions struct {
	TemplateUUID  string
	Image         string
	Ports         []string
	Env           []string
	EnvFiles      []string
	OfferID       int
	DiskSize      string
	DockerOptions string
	AltName       string
	CouponCode    string
	VolumeID      int
	// VolumeKey is the opened key of VolumeID (base64 of 32 bytes), put there
	// by the command after it asked for the passphrase.
	VolumeKey       string
	VolumeMountPath string
	// StopAfterMinutes and MaxSpendUSD are the pod's stop limit (--ttl,
	// --max-spend): the pod stops by itself at the earlier of the two.
	StopAfterMinutes int
	MaxSpendUSD      float64
}

// buildPodCreateRequest checks the options and returns the request body.
//
// A pod is created from a template (--template) or straight from a public
// image (--image). Ports and environment variables can be given with either:
// they travel as the API's "ports" list and "env" object, so a value may hold
// spaces, quotes, $ or backslashes without any shell quoting on the host.
func buildPodCreateRequest(o podCreateOptions) (map[string]any, error) {
	template := strings.TrimSpace(o.TemplateUUID)
	image := strings.TrimSpace(o.Image)
	switch {
	case template == "" && image == "":
		return nil, fmt.Errorf("--template or --image is required")
	case template != "" && image != "":
		return nil, fmt.Errorf("use --template or --image, not both")
	}
	if strings.TrimSpace(o.DiskSize) == "" {
		return nil, fmt.Errorf("--disk is required")
	}
	if o.OfferID <= 0 {
		return nil, fmt.Errorf("--offer is required")
	}

	body := map[string]any{
		"offers_id":      o.OfferID,
		"disk_size":      o.DiskSize,
		"docker_options": o.DockerOptions,
		"altname":        o.AltName,
		"coupon_code":    o.CouponCode,
	}
	if image != "" {
		body["image"] = image
	} else {
		body["template_uuid"] = template
	}

	ports := make([]string, 0, len(o.Ports))
	for _, port := range o.Ports {
		port = strings.TrimSpace(port)
		if port == "" {
			return nil, fmt.Errorf("--port needs a value such as 8080, 8080/http or 8080:8080")
		}
		ports = append(ports, port)
	}
	if len(ports) > 0 {
		body["ports"] = ports
	}

	env := map[string]string{}
	for _, path := range o.EnvFiles {
		entries, err := readEnvFile(path)
		if err != nil {
			return nil, err
		}
		for name, value := range entries {
			env[name] = value
		}
	}
	// --env after --env-file: a variable given on the command line wins.
	for _, entry := range o.Env {
		name, value, err := splitEnvAssignment(entry)
		if err != nil {
			return nil, err
		}
		env[name] = value
	}
	if len(env) > 0 {
		body["env"] = env
	}

	if o.VolumeID > 0 {
		if o.VolumeKey == "" {
			return nil, fmt.Errorf("--volume-id needs the volume's key: the passphrase was not given")
		}
		mountPath := strings.TrimSpace(o.VolumeMountPath)
		if mountPath == "" {
			mountPath = volumeDefaultMountPath
		}
		body["volume_id"] = o.VolumeID
		body["volume_key"] = o.VolumeKey
		body["volume_mount_path"] = mountPath
	} else if strings.TrimSpace(o.VolumeMountPath) != "" {
		return nil, fmt.Errorf("--volume-mount-path goes with --volume-id")
	}
	if o.StopAfterMinutes < 0 || o.MaxSpendUSD < 0 {
		return nil, fmt.Errorf("--ttl and --max-spend cannot be negative")
	}
	if o.StopAfterMinutes > 0 {
		body["stop_after_minutes"] = o.StopAfterMinutes
	}
	if o.MaxSpendUSD > 0 {
		body["max_spend_usd"] = o.MaxSpendUSD
	}
	return body, nil
}

// splitEnvAssignment reads NAME=value. Everything after the first "=" is the
// value, exactly as given.
func splitEnvAssignment(entry string) (string, string, error) {
	name, value, found := strings.Cut(entry, "=")
	name = strings.TrimSpace(name)
	if !found || name == "" {
		return "", "", fmt.Errorf("--env must be NAME=value, got %q", entry)
	}
	if strings.ContainsAny(value, "\n\r") {
		return "", "", fmt.Errorf("the value of %s contains a line break, which a pod's environment cannot carry", name)
	}
	return name, value, nil
}

// readEnvFile reads NAME=value lines the way docker's --env-file does: blank
// lines and lines starting with # are skipped, values are taken literally.
func readEnvFile(path string) (map[string]string, error) {
	data, err := app.ReadLocalFile(path)
	if err != nil {
		return nil, fmt.Errorf("--env-file: %w", err)
	}
	entries := map[string]string{}
	for number, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		name, value, found := strings.Cut(trimmed, "=")
		name = strings.TrimSpace(name)
		if !found || name == "" {
			return nil, fmt.Errorf("--env-file %s line %d: expected NAME=value", path, number+1)
		}
		entries[name] = value
	}
	return entries, nil
}

func podCreateEndpoint(kind string, job bool) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "gpu":
		if job {
			return podsAPIPath("createjob"), nil
		}
		return podsAPIPath("createpod"), nil
	case "cpu":
		if job {
			return podsAPIPath("createjob_cpu"), nil
		}
		return podsAPIPath("createpod_cpu"), nil
	}
	return "", fmt.Errorf("--kind must be gpu or cpu")
}
