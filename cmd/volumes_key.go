package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"quickpod-cli/internal/app"
	"quickpod-cli/internal/volumekey"
)

// Encrypted network volumes.
//
// A volume's key is made on this computer and the platform only ever stores it
// wrapped with a key derived from the passphrase (internal/volumekey, the same
// scheme as the console, so volumes are interchangeable between the two). To
// attach a volume the CLI fetches the wrapped key, opens it with the
// passphrase and sends the key in the one request that needs it.
//
// The passphrase is used exactly as given - not trimmed, like the console -
// and comes from, in this order: --passphrase-file, QUICKPOD_VOLUME_PASSPHRASE,
// a hidden prompt. It is never a command-line argument: those show in the
// process list and the shell history.

const (
	volumePassphraseEnv      = "QUICKPOD_VOLUME_PASSPHRASE"
	volumeMinPassphraseChars = 12
	volumeDefaultMountPath   = "/workspace/volume"
	volumeKeyNotice          = "Network volumes are encrypted with a key only you hold. QuickPod cannot read or recover them: if you lose the passphrase, the data is lost."
)

var volumeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

func validateVolumeName(name string) error {
	if !volumeNamePattern.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("--name must be 1 to 63 characters: letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	return nil
}

// readVolumePassphrase returns the passphrase. With confirm (a new volume) a
// typed passphrase is asked twice and must have the console's minimum length.
func readVolumePassphrase(file string, confirm bool) (string, error) {
	passphrase, typed, err := volumePassphraseFromSources(file)
	if err != nil {
		return "", err
	}
	if passphrase == "" {
		return "", errors.New("the passphrase is empty")
	}
	if confirm {
		if utf8.RuneCountInString(passphrase) < volumeMinPassphraseChars {
			return "", fmt.Errorf("the passphrase must have at least %d characters", volumeMinPassphraseChars)
		}
		if typed {
			again, err := promptPassphrase("Repeat the passphrase: ")
			if err != nil {
				return "", err
			}
			if again != passphrase {
				return "", errors.New("the two passphrases differ")
			}
		}
	}
	return passphrase, nil
}

func volumePassphraseFromSources(file string) (passphrase string, typed bool, err error) {
	if app.BrowserBuild {
		return "", false, errors.New("an encrypted volume needs its passphrase, which the console terminal cannot ask for: use the console's own pages or the installed CLI")
	}
	if strings.TrimSpace(file) != "" {
		data, err := app.ReadLocalFile(file)
		if err != nil {
			return "", false, fmt.Errorf("--passphrase-file: %w", err)
		}
		// One line ending is the file's, not the passphrase's.
		text := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
		return text, false, nil
	}
	if value, ok := os.LookupEnv(volumePassphraseEnv); ok && value != "" {
		return value, false, nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", false, fmt.Errorf("no passphrase: use --passphrase-file or %s (there is no terminal to ask on)", volumePassphraseEnv)
	}
	value, err := promptPassphrase("Volume passphrase: ")
	return value, true, err
}

// promptPassphrase reads a hidden line and returns it untrimmed.
func promptPassphrase(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	secret, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	return string(secret), nil
}

// volumeKeyForRequest fetches the wrapped key of the caller's volume and
// opens it with the passphrase: the volume_key of an attach request.
func volumeKeyForRequest(ctx context.Context, volumeID int, passphraseFile string) (string, error) {
	if volumeID <= 0 {
		return "", fmt.Errorf("--volume-id is required")
	}
	var volume map[string]json.RawMessage
	if err := getJSON(ctx, fmt.Sprintf("/update/user_volumes/%d", volumeID), true, &volume); err != nil {
		return "", err
	}
	var material volumekey.Material
	_ = json.Unmarshal(volume["wrapped_key"], &material.WrappedKey)
	_ = json.Unmarshal(volume["key_salt"], &material.KeySalt)
	_ = json.Unmarshal(volume["key_nonce"], &material.KeyNonce)
	_ = json.Unmarshal(volume["kdf"], &material.KDF)
	_ = json.Unmarshal(volume["kdf_iterations"], &material.KDFIterations)
	if material.WrappedKey == "" {
		return "", fmt.Errorf("volume %d has no key material for this account (only its owner can attach it)", volumeID)
	}
	passphrase, err := readVolumePassphrase(passphraseFile, false)
	if err != nil {
		return "", err
	}
	key, err := volumekey.UnwrapForRequest(material, passphrase)
	switch {
	case errors.Is(err, volumekey.ErrWrongPassphrase):
		return "", fmt.Errorf("wrong passphrase for volume %d", volumeID)
	case err != nil:
		return "", fmt.Errorf("the key material of volume %d cannot be used", volumeID)
	}
	return key, nil
}

func newStorageVolumesCreateCmd() *cobra.Command {
	var name string
	var sizeGB int
	var region string
	var passphraseFile string

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an encrypted network volume",
		Long: volumeKeyNotice + "\n\n" +
			"The key is made on this computer; QuickPod stores only the key wrapped with your passphrase.\n" +
			"The passphrase is read from --passphrase-file, from " + volumePassphraseEnv + ", or asked for (hidden, twice).\n" +
			"It is used exactly as given and must have at least 12 characters. A volume created here can be\n" +
			"attached from the console with the same passphrase, and the other way round.",
		Example: "  quickpod storage volumes create --name datasets --size-gb 100\n  quickpod storage volumes create --name datasets --size-gb 100 --region eu --passphrase-file ~/.secrets/volume-pass",
		// The NFS flags of the old volumes are accepted and ignored, so an old
		// script reaches the explanation below instead of a flag error.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireAuth(); err != nil {
				return err
			}
			if err := validateVolumeName(name); err != nil {
				return err
			}
			if sizeGB < 1 {
				return fmt.Errorf("--size-gb is required (whole GB, at least 1)")
			}
			region = strings.ToLower(strings.TrimSpace(region))
			if region != "" && region != "us" && region != "eu" {
				return fmt.Errorf("--region must be us or eu (see `quickpod storage regions`)")
			}
			passphrase, err := readVolumePassphrase(passphraseFile, true)
			if err != nil {
				return err
			}
			key, err := volumekey.GenerateKey()
			if err != nil {
				return fmt.Errorf("could not make a volume key: %w", err)
			}
			material, err := volumekey.Wrap(key, passphrase)
			for i := range key {
				key[i] = 0
			}
			if err != nil {
				return errors.New("could not wrap the volume key")
			}
			// What was wrapped must open again before anything is created.
			if _, err := volumekey.Unwrap(material, passphrase); err != nil {
				return errors.New("could not verify the wrapped volume key")
			}
			requestBody := map[string]any{
				"name": name, "size_gb": sizeGB,
				"wrapped_key": material.WrappedKey, "key_salt": material.KeySalt, "key_nonce": material.KeyNonce,
				"kdf": material.KDF, "kdf_iterations": material.KDFIterations,
			}
			if region != "" {
				requestBody["region"] = region
			}
			ctx := context.Background()
			var response map[string]any
			if err := postJSON(ctx, "/update/user_volumes", requestBody, true, &response); err != nil {
				return err
			}
			for _, field := range []string{"wrapped_key", "key_salt", "key_nonce", "kdf", "kdf_iterations"} {
				delete(response, field)
			}
			fmt.Fprintln(os.Stderr, "Keep the passphrase safe: QuickPod cannot recover it, and without it the data is lost.")
			return renderTableOrJSON(response, []string{"KEY", "VALUE"}, orderedDisplayKeyValueRows(response, "id", "name", "size_gb", "status", "region", "region_label", "hourly_rate"))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "volume name")
	cmd.Flags().IntVar(&sizeGB, "size-gb", 0, "volume size in GB")
	cmd.Flags().StringVar(&region, "region", "", "us or eu; default: the region nearest to you")
	cmd.Flags().StringVar(&passphraseFile, "passphrase-file", "", "file holding the passphrase (instead of the prompt)")
	return cmd
}
