package cmd

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/selfupdate"
	"github.com/ConductorOne/c1i/internal/transport"
	"github.com/spf13/cobra"
	"golang.org/x/mod/module"
)

var upgradeChannels = map[string]bool{"stable": true, "latest": true, "preview": true}

var upgradeCmd = &cobra.Command{
	Use:     "upgrade",
	Aliases: []string{"update"},
	Short:   "Upgrade c1i to the latest release from the C1.ai distribution center",
	Long: `Check for and install a newer c1i release.

Release channels come from the C1.ai distribution center (dist.conductorone.com):
"stable" by default, or "latest" and "preview" via --channel. Before replacing
anything, upgrade verifies the release manifest's Sigstore signature (signed by
the release workflow run for that c1i tag) and the download's SHA-256 from that
manifest.

Only a standalone binary is replaced in place. For a Homebrew, "go install", or
container-image install, upgrade prints that method's upgrade command instead
and exits 0. --check prints a JSON report and changes nothing; --dry-run
verifies the release and prints a JSON preview of what it would do,
installing nothing.

  c1i upgrade                       # upgrade to the latest stable release (asks first)
  c1i upgrade --check               # report whether a newer release is available
  c1i upgrade --channel latest -y   # take the newest release without prompting`,
	RunE: func(cmd *cobra.Command, args []string) error {
		channel, _ := cmd.Flags().GetString("channel")
		if !upgradeChannels[channel] {
			return &usageError{fmt.Errorf("unknown --channel %q: expected stable, latest, or preview", channel)}
		}
		checkOnly, _ := cmd.Flags().GetBool("check")
		if !checkOnly { // a run or preview prints no projectable object
			if err := refuseMutationFields(cmd); err != nil {
				return err
			}
		}
		assumeYes, _ := cmd.Flags().GetBool("yes")
		out := cmd.OutOrStdout()

		dist := newUpgradeClient()
		idx, err := dist.Index(cmd.Context())
		if err != nil {
			return externalServiceError(err, "reading release channels")
		}
		target := idx.Channels[channel]
		if target == "" {
			return &upstreamError{fmt.Errorf("the distribution center lists no %q channel", channel)}
		}
		// index.json is unsigned, so this yank check is best-effort (see README).
		if e, ok := idx.Semvers[target]; ok && e.Yanked {
			return &upstreamError{fmt.Errorf("the %q channel points at %q, which has been yanked; try again later", channel, target)}
		}

		current := Version
		cmp := 0
		if isReleaseVersion(current) {
			var ok bool
			if cmp, ok = selfupdate.CompareVersions(current, target); !ok {
				return &upstreamError{fmt.Errorf("cannot compare current version %q with %q", current, target)}
			}
		}
		if checkOnly {
			return writeUpgradeReport(cmd, current, target, channel, isReleaseVersion(current) && cmp < 0)
		}
		if dryRunActive() && (!isReleaseVersion(current) || cmp >= 0) {
			report, err := newUpgradeReport(current, target, channel, false)
			if err != nil {
				return err
			}
			return writeUpgradePreview(cmd, report, nil)
		}
		switch {
		case !isReleaseVersion(current):
			if _, err := fmt.Fprintf(out, "c1i is a development build (version %q); `c1i upgrade` works on released binaries.\n", current); err != nil {
				return wrapOutputErr(err)
			}
			if _, err := fmt.Fprintf(out, "The current %s release is %q.\n", channel, target); err != nil {
				return wrapOutputErr(err)
			}
			return nil
		case cmp == 0:
			if _, err := fmt.Fprintf(out, "c1i %s is current on the %s channel.\n", current, channel); err != nil {
				return wrapOutputErr(err)
			}
			return nil
		case cmp > 0:
			if _, err := fmt.Fprintf(out, "c1i %s is newer than the %s channel (%q); nothing to do.\n", current, channel, target); err != nil {
				return wrapOutputErr(err)
			}
			if latest := idx.Channels["latest"]; channel == "stable" && newerRelease(latest, current) && !idx.Semvers[latest].Yanked {
				if _, err := fmt.Fprintln(out, "(Pass --channel latest to track the newest release.)"); err != nil {
					return wrapOutputErr(err)
				}
			}
			return nil
		}

		execPath, err := upgradeExecutable()
		if err != nil {
			return fmt.Errorf("locating the running binary: %w", err)
		}
		if method, hint := selfupdate.Detect(execPath, runtime.GOOS); method != selfupdate.Standalone {
			if dryRunActive() {
				report, err := newUpgradeReport(current, target, channel, true)
				if err != nil {
					return err
				}
				return writeUpgradePreview(cmd, report, nil)
			}
			if _, err := fmt.Fprintf(out, "Not upgrading in place: %s\n", hint); err != nil {
				return wrapOutputErr(err)
			}
			return nil
		}
		installDir := filepath.Dir(execPath)
		if err := selfupdate.CheckWritable(installDir); err != nil {
			return fmt.Errorf("cannot write to the install directory %s: %w", installDir, err)
		}

		entry, ok := idx.Semvers[target]
		if !ok || entry.Manifest == "" {
			return &upstreamError{fmt.Errorf("no manifest listed for %q", target)}
		}
		manifest, manifestBytes, err := dist.ManifestRaw(cmd.Context(), entry.Manifest)
		if err != nil {
			return externalServiceError(err, "reading the %q manifest", target)
		}
		if cmp, ok := selfupdate.CompareVersions(manifest.Semver, target); !ok || cmp != 0 {
			return &upstreamError{fmt.Errorf("manifest for %q reports version %q; refusing the mismatch", target, manifest.Semver)}
		}
		if manifest.SignatureBundleHref == "" {
			return externalServiceError(errors.New("bundle not listed; this copy cannot verify the release; reinstall: download the current build from https://dist.conductorone.com/ConductorOne/c1i or use the install method in the README's Installation section"), "verifying the %q release", target)
		}
		manifestBundle, err := dist.GetBytes(cmd.Context(), manifest.SignatureBundleHref)
		if err != nil {
			return externalServiceError(err, "download failed for %q manifest bundle; try again; if the failure persists, reinstall from https://dist.conductorone.com/ConductorOne/c1i", target)
		}
		if err := dist.VerifyManifest(cmd.Context(), manifestBytes, manifestBundle,
			selfupdate.ReleaseSourceRepositoryURI, manifest.Semver, selfupdate.ReleaseSANPattern); err != nil {
			var download *selfupdate.TrustRootError
			if errors.As(err, &download) {
				return externalServiceError(err, "download failed for the Sigstore trust root; try again; if the failure persists, reinstall from https://dist.conductorone.com/ConductorOne/c1i")
			}
			return externalServiceError(err, "verifying the %q release", target)
		}

		asset, ok := manifest.Assets[selfupdate.PlatformKey()]
		if !ok {
			return &upstreamError{fmt.Errorf("%s has no build for %s", target, selfupdate.PlatformKey())}
		}
		if dryRunActive() {
			if err := asset.Check(); err != nil {
				return externalServiceError(err, "downloading %s", target)
			}
			report, err := newUpgradeReport(current, target, channel, true)
			if err != nil {
				return err
			}
			report.AssetURL, report.SHA256, report.Destination = asset.Href, asset.SHA256, execPath
			return writeUpgradePreview(cmd, report, []previewRequest{{Method: "GET", URL: asset.Href}})
		}

		unlock, err := selfupdate.LockExecutable(execPath)
		if err != nil {
			return err
		}
		defer unlock()
		// Re-read under the lock: a concurrent upgrade may have replaced the binary.
		current, err = installedVersion(execPath)
		if err != nil {
			return fmt.Errorf("reading the installed c1i version: %w", err)
		}
		if cmp, ok := selfupdate.CompareVersions(current, target); !ok {
			return &upstreamError{fmt.Errorf("cannot compare installed version %q with %s", current, target)}
		} else if cmp >= 0 {
			if _, err := fmt.Fprintf(out, "Installed c1i is %s; nothing to do.\n", current); err != nil {
				return wrapOutputErr(err)
			}
			return nil
		}
		upgradeProgress(out, "A newer %s release is available: %s -> %s.\n", channel, current, target)

		if !assumeYes {
			ok, err := confirm(cmd, fmt.Sprintf("Upgrade c1i %s -> %s, replacing %s?", current, target, execPath))
			if err != nil {
				return err
			}
			if !ok {
				if _, err := fmt.Fprintln(out, "Upgrade cancelled."); err != nil {
					return wrapOutputErr(err)
				}
				return nil
			}
		}

		upgradeProgress(out, "Downloading %s...\n", asset.Filename)
		bin, err := dist.FetchBinary(cmd.Context(), asset)
		if err != nil {
			return externalServiceError(err, "downloading %s", target)
		}
		if err := selfupdate.ReplaceExecutable(execPath, bin); err != nil {
			return fmt.Errorf("installing into %s: %w", installDir, err)
		}
		if _, err := fmt.Fprintf(out, "Upgraded c1i %s -> %s.\n", current, target); err != nil {
			return appliedAfter("c1i was upgraded", wrapOutputErr(err))
		}
		return nil
	},
}

// Test seams.
var (
	newUpgradeClient = func() *selfupdate.Client {
		doer := func(limit int64) selfupdate.Doer {
			return transport.New(nil, append(globalTransportOptions(), transport.WithMaxResponseBytes(limit))...)
		}
		return &selfupdate.Client{HTTP: doer(selfupdate.MaxMetadataBytes), Download: doer(selfupdate.MaxArtifactBytes)}
	}
	upgradeExecutable = selfupdate.ExecutablePath
	installedVersion  = selfupdate.InstalledVersion
)

func init() {
	upgradeCmd.Flags().Bool("check", false, "Print a JSON report of whether a newer release is available; change nothing")
	upgradeCmd.Flags().String("channel", "stable", "Release channel: stable, latest, or preview")
	_ = upgradeCmd.RegisterFlagCompletionFunc("channel", cobra.FixedCompletions([]string{"stable", "latest", "preview"}, cobra.ShellCompDirectiveNoFileComp))
	upgradeCmd.Flags().BoolP("yes", "y", false, "Skip the confirmation prompt")
	markChangesState(upgradeCmd)
	markPreviewFlag(upgradeCmd, "check")
	rootCmd.AddCommand(upgradeCmd)
}

// upgradeReport is the `upgrade --check` report and the `upgrade --dry-run`
// preview's `.upgrade`: one struct, so they cannot drift. Fields are in key
// order; the last three are set only when an update is available on a
// standalone install.
type upgradeReport struct {
	Channel         string `json:"channel"`
	Current         string `json:"current"`
	InstallMethod   string `json:"install_method"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"update_available"`
	UpgradeCommand  string `json:"upgrade_command,omitempty"`
	AssetURL        string `json:"asset_url,omitempty"`
	Destination     string `json:"destination,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
}

func newUpgradeReport(current, target, channel string, available bool) (upgradeReport, error) {
	execPath, err := upgradeExecutable()
	if err != nil {
		return upgradeReport{}, fmt.Errorf("locating the running binary: %w", err)
	}
	method, _ := selfupdate.Detect(execPath, runtime.GOOS)
	return upgradeReport{
		Channel: channel, Current: current, InstallMethod: method.String(), Latest: target,
		UpdateAvailable: available, UpgradeCommand: method.Command(),
	}, nil
}

func writeUpgradeReport(cmd *cobra.Command, current, target, channel string, available bool) error {
	report, err := newUpgradeReport(current, target, channel, available)
	if err != nil {
		return err
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	return writeObject(cmd, data)
}

// writeUpgradePreview prints the --dry-run document for every non-error path.
// requests lists the download a real run would add; the manifest and signature
// fetches already happened during the preview.
func writeUpgradePreview(cmd *cobra.Command, report upgradeReport, reqs []previewRequest) error {
	return writePreviewDoc(cmd, previewOutput{DryRun: true, Requests: reqs, Upgrade: &report}, "dry run: nothing was installed")
}

// externalServiceError classifies a failure talking to a service beyond C1 (the
// release host, the OpenAPI spec host, the docs site) as upstream (8), except
// that a 404, 429 or 5xx keeps its own exit code. None of these hosts needs
// auth or takes input from the caller, so for a refused redirect, a redirect
// loop, a bad path, or any other 4xx the status is dropped and the exit code
// is 8.
func externalServiceError(err error, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		if s := apiErr.StatusCode; s == 404 || s == 429 || s >= 500 {
			return &upstreamError{fmt.Errorf("%s: %w", msg, err)}
		}
		return &upstreamError{fmt.Errorf("%s: %v", msg, err)}
	}
	var redirErr *client.RedirectError
	var pathErr *client.PathError
	var loopErr *client.RedirectLoopError
	if errors.As(err, &redirErr) || errors.As(err, &pathErr) || errors.As(err, &loopErr) {
		return &upstreamError{fmt.Errorf("%s: %v", msg, err)}
	}
	return &upstreamError{fmt.Errorf("%s: %w", msg, err)}
}

// newerRelease reports whether candidate is a version newer than current.
func newerRelease(candidate, current string) bool {
	cmp, ok := selfupdate.CompareVersions(candidate, current)
	return ok && cmp > 0
}

// isReleaseVersion reports whether v is a release tag. A source build reports
// "dev" or, since Go 1.24, a pseudo-version such as
// v0.8.1-0.20261005220836-bb1be01ebd69; neither is a release to upgrade from.
func isReleaseVersion(v string) bool {
	if module.IsPseudoVersion(v) {
		return false
	}
	_, ok := selfupdate.CompareVersions(v, v)
	return ok
}

// upgradeProgress prints a step that precedes the result and ignores its
// error: with --yes, a closed stdout fails the run only at the result line,
// after the binary is replaced (exit 1, applied: true).
func upgradeProgress(out io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(out, format, args...)
}

// confirm asks a yes/no question. It requires --yes when stdin is not a
// terminal, so a non-interactive run never blocks or silently proceeds.
func confirm(cmd *cobra.Command, prompt string) (bool, error) {
	if !isTerminal() {
		return false, &usageError{fmt.Errorf("re-run with --yes to upgrade without a prompt (stdin is not a terminal)")}
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s [y/N] ", prompt)
	scanner := bufio.NewScanner(cmd.InOrStdin())
	if !scanner.Scan() {
		return false, nil
	}
	answer := strings.TrimSpace(strings.ToLower(scanner.Text()))
	return answer == "y" || answer == "yes", nil
}
