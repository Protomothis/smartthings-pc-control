package main

// `smartthings-pc-control update` (#185, docs/design/linux-agent.md §6.4):
// the verified way to move a Linux install to a newer release. The daemon
// never runs this itself; it only announces new releases.
//
//	update --check   installed vs latest, exit 10 when an update exists
//	update           (root) verify, download, install, restart
//	  --pre          consider prereleases (rc) too, this run only
//	  --stable       releases only, this run only
//	update --channel pre|stable
//	                 (root) save the update channel, then check by it
//	  --version vX   that release instead of the newest
//	  --force        install even when it is not newer (reinstall, downgrade)
//
// Every install goes through the release's update-linux.json, signed with
// the same ed25519 key as the Windows update.json and checked against the
// embedded release.PublicKey before anything is downloaded; the package is
// then checked against the manifest's SHA-256 and size. A release without
// the manifest, or with one that does not verify, is never installed.
//
// Which releases are considered (#198): --pre/--stable for this run, else
// config.json's update_channel (a plain user's --check asks the running
// daemon, channel.go), else stable. The first line says which and why.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

// updateCommand is what the status and the update notification tell the
// user to run.
const updateCommand = "sudo smartthings-pc-control update"

// exitUpdateAvailable is `update --check`'s exit code when a newer release
// is out (0: up to date, 1: the check failed).
const exitUpdateAvailable = 10

// updateTimeout bounds one whole update (lookups, download, install).
const updateTimeout = 15 * time.Minute

// maxPackageSize caps a download whose manifest entry has no size.
const maxPackageSize = 256 << 20

// The service, and the files a tar.gz install (packaging/linux/install.sh)
// put on the system.
const (
	serviceName    = "smartthings-pc-control"
	binName        = "smartthings-pc-control"
	tarBinPath     = "/usr/local/bin/" + binName
	tarUnitPath    = "/etc/systemd/system/" + serviceName + ".service"
	tarDesktopPath = "/usr/local/share/applications/" + binName + ".desktop"
	tarIconDir     = "/usr/local/share/icons/hicolor"
	// The SSH login update notice (packaging/linux/motd), where the
	// distribution has update-motd.
	motdDir     = "/etc/update-motd.d"
	tarMOTDPath = motdDir + "/90-" + binName
)

// tarIcons are the icons install.sh copies under tarIconDir (the same list
// as its ICONS).
var tarIcons = []string{
	"scalable/apps/" + binName + ".svg",
	"48x48/apps/" + binName + ".png",
	"128x128/apps/" + binName + ".png",
	"256x256/apps/" + binName + ".png",
}

// cmdRunner runs a program and returns its combined output.
type cmdRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

// execRunner is the production cmdRunner. apt and dpkg must not stop to
// ask anything.
func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // fixed tool names (dpkg-query, apt-get, dpkg, systemctl), no shell
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	return cmd.CombinedOutput()
}

// updater holds everything `update` touches, so tests swap the network,
// the commands and the file system root.
type updater struct {
	version string
	goos    string
	arch    string
	client  *http.Client
	listURL string // release list (release.API)
	tagURL  string // one release by tag (release.TagAPI)
	pub     ed25519.PublicKey

	run        cmdRunner
	lookPath   func(string) (string, error)
	isRoot     func() bool
	executable func() (string, error)
	// root prefixes the system paths above ("" in production).
	root string
	// tmpDir holds the download while it is checked and installed.
	tmpDir string
	// configDir holds config.json (update_channel); runDir the daemon's
	// update-channel file (channel.go). "" reads nothing: stable.
	configDir, runDir string
	// stateDir holds the login update notice (motd.go), removed after an
	// install ("" leaves it).
	stateDir string

	stdout, stderr io.Writer
}

func newUpdater(version string, stdout, stderr io.Writer) *updater {
	return &updater{
		version:    version,
		goos:       runtime.GOOS,
		arch:       runtime.GOARCH,
		client:     &http.Client{Timeout: updateTimeout},
		listURL:    release.API,
		tagURL:     release.TagAPI,
		pub:        release.PublicKey,
		run:        execRunner,
		lookPath:   exec.LookPath,
		isRoot:     isRoot,
		executable: os.Executable,
		tmpDir:     "/var/tmp",
		configDir:  defaultPaths.Config,
		runDir:     defaultPaths.Run,
		stateDir:   defaultPaths.State,
		stdout:     stdout,
		stderr:     stderr,
	}
}

// updateOptions are the parsed flags.
type updateOptions struct {
	check, pre, stable, force bool
	version                   string
	// channel is --channel: save it, then check (#198).
	channel string
	// saved is set once --channel was saved: what to add below the
	// channel line (a restart hint, or "").
	saved *string
}

func parseUpdateFlags(args []string, stderr io.Writer) (updateOptions, error) {
	var o updateOptions
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&o.check, "check", false, "only compare the installed version with the latest (exit 10: update available)")
	fs.BoolVar(&o.pre, "pre", false, "consider prereleases (rc) too, this run only")
	fs.BoolVar(&o.stable, "stable", false, "consider releases only, this run only")
	fs.StringVar(&o.channel, "channel", "", "save the update channel (pre or stable; root), then check by it")
	fs.BoolVar(&o.force, "force", false, "install even when the release is not newer (reinstall or downgrade)")
	fs.StringVar(&o.version, "version", "", "install this release (v1.3.0) instead of the newest")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.version != "" && !strings.HasPrefix(o.version, "v") {
		o.version = "v" + o.version
	}
	if o.pre && o.stable {
		return o, errors.New("--pre and --stable cannot go together")
	}
	if o.channel != "" {
		switch o.channel = strings.ToLower(strings.TrimSpace(o.channel)); {
		case o.channel != release.ChannelPre && o.channel != release.ChannelStable:
			return o, fmt.Errorf("--channel is pre or stable, not %q", o.channel)
		case o.pre || o.stable || o.version != "" || o.force:
			return o, errors.New("--channel saves the channel and checks; it takes no --pre, --stable, --version or --force")
		}
		o.check = true
	}
	return o, nil
}

// runUpdate is `update`; the return value is the exit code.
func runUpdate(ctx context.Context, u *updater, args []string) int {
	o, err := parseUpdateFlags(args, u.stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(u.stderr, "update:", err)
		return 2
	}
	if o.channel != "" {
		note, err := u.saveChannel(ctx, o.channel)
		if err != nil {
			fmt.Fprintln(u.stderr, "update:", err)
			return 1
		}
		o.saved = note
	}
	if !o.check {
		if u.goos != "linux" {
			fmt.Fprintln(u.stderr, "update: installs on Linux only (update --check works anywhere)")
			return 1
		}
		if !u.isRoot() {
			fmt.Fprintln(u.stderr, "update: installing needs root: "+updateCommand)
			return 1
		}
	}
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()

	ch := u.chooseChannel(o)
	if o.version != "" {
		fmt.Fprintf(u.stdout, "Channel:   not used (--version %s)\n", o.version)
	} else {
		fmt.Fprintf(u.stdout, "Channel:   %s\n", ch)
		if ch.note != "" {
			fmt.Fprintln(u.stdout, ch.note)
		}
	}
	rel, err := u.findRelease(ctx, o, ch.channel)
	if err != nil {
		fmt.Fprintln(u.stderr, "update: release lookup failed:", err)
		return 1
	}
	newer := release.IsNewer(u.version, rel.TagName)
	if o.check {
		return u.report(rel, newer, o)
	}
	if !newer && !o.force {
		if c, ok := release.Compare(u.version, rel.TagName); ok && c == 0 {
			fmt.Fprintf(u.stdout, "Already at %s (--force reinstalls it).\n", rel.TagName)
		} else {
			fmt.Fprintf(u.stdout, "%s is not newer than this build (%s); --force installs it anyway.\n", rel.TagName, u.version)
		}
		return 0
	}
	if err := u.install(ctx, rel, o.force); err != nil {
		fmt.Fprintln(u.stderr, "update:", err)
		return 1
	}
	return 0
}

// findRelease is the release `update` works with: the pinned tag, or the
// newest release channel offers (release.NewestIn).
func (u *updater) findRelease(ctx context.Context, o updateOptions, channel string) (*release.Info, error) {
	if o.version != "" {
		return release.FetchTag(ctx, u.client, u.tagURL, o.version)
	}
	rel, _, err := release.FetchIn(ctx, u.client, u.listURL, channel)
	return rel, err
}

// report is `update --check`'s output and exit code.
func (u *updater) report(rel *release.Info, newer bool, o updateOptions) int {
	fmt.Fprintf(u.stdout, "Installed: %s\n", u.version)
	label := "Latest:   "
	if o.version != "" {
		label = "Release:  "
	}
	fmt.Fprintf(u.stdout, "%s %s", label, rel.TagName)
	if rel.Prerelease {
		fmt.Fprint(u.stdout, " (prerelease)")
	}
	fmt.Fprintln(u.stdout)
	// Only a release this run could install needs the note: an older stable
	// seen from an rc (v1.2.8 from v1.3.0-rc5) is not offered anyway.
	_, isRelease := release.ParseVersion(u.version)
	if (newer || o.version != "" || !isRelease) && release.AssetURL(rel, release.LinuxManifestName) == "" {
		fmt.Fprintf(u.stdout, "  %s has no signed Linux manifest: update cannot install it (use get.sh or the package)\n", rel.TagName)
	}
	if !isRelease {
		fmt.Fprintln(u.stdout, "This build is not a release, so it is not compared.")
		return 0
	}
	if !newer {
		fmt.Fprintln(u.stdout, "Up to date.")
		return 0
	}
	cmd := updateCommand
	switch {
	case o.version != "":
		cmd += " --version " + rel.TagName
	case o.pre:
		cmd += " --pre"
	case o.stable:
		cmd += " --stable"
	}
	fmt.Fprintf(u.stdout, "Update available: %s\n", cmd)
	return exitUpdateAvailable
}

// install verifies the release's Linux manifest, downloads and checks the
// package for this machine and installs it.
func (u *updater) install(ctx context.Context, rel *release.Info, force bool) error {
	kind := u.detectKind(ctx)
	m, err := release.FetchSignedManifest(ctx, u.client, rel, release.LinuxManifestName, release.LinuxManifestSigName, u.pub)
	switch {
	case errors.Is(err, release.ErrNoManifest):
		return fmt.Errorf("%s has no signed Linux manifest (%s); install it with get.sh or the package by hand", rel.TagName, release.LinuxManifestName)
	case err != nil:
		return fmt.Errorf("%s: not installing: %w", release.LinuxManifestName, err)
	}
	if !m.Allows(u.version) && !force {
		return fmt.Errorf("%s needs at least %s installed first (--force skips this)", m.Version, m.MinVersion)
	}
	asset, ok := m.AssetForKind(u.arch, kind)
	if !ok {
		return fmt.Errorf("%s has no %s package for %s", m.Version, kind, u.arch)
	}
	if asset.Name != filepath.Base(asset.Name) || strings.ContainsAny(asset.Name, `/\`) {
		return fmt.Errorf("manifest asset name %q is not a file name", asset.Name)
	}
	url := release.AssetURL(rel, asset.Name)
	if url == "" {
		return fmt.Errorf("release %s does not carry %s", rel.TagName, asset.Name)
	}

	dir, err := os.MkdirTemp(u.tmpDir, binName+"-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// apt reads a local .deb as its _apt user where it can.
	_ = os.Chmod(dir, 0o755)
	file := filepath.Join(dir, asset.Name)
	fmt.Fprintf(u.stdout, "Downloading %s (%s)...\n", asset.Name, m.Version)
	if err := u.download(ctx, url, file, asset); err != nil {
		return fmt.Errorf("%s: %w", asset.Name, err)
	}
	fmt.Fprintf(u.stdout, "Verified %s against the signed manifest (sha256 %s).\n", asset.Name, asset.SHA256)

	switch kind {
	case release.KindDeb:
		if err := u.installDeb(ctx, file, force); err != nil {
			return err
		}
		// The package's postinst restarted the service if it was running.
		if _, err := u.run(ctx, "systemctl", "is-active", "--quiet", serviceName); err != nil {
			if err := u.restart(ctx); err != nil {
				return err
			}
		}
	default:
		unitChanged, err := u.installTar(file, filepath.Join(dir, "x"), strings.TrimSuffix(asset.Name, ".tar.gz"))
		if err != nil {
			return err
		}
		if unitChanged {
			if out, err := u.run(ctx, "systemctl", "daemon-reload"); err != nil {
				return fmt.Errorf("systemctl daemon-reload: %v: %s", err, strings.TrimSpace(string(out)))
			}
		}
		if err := u.restart(ctx); err != nil {
			return err
		}
	}
	u.clearUpdateNoticeAfterInstall()
	fmt.Fprintf(u.stdout, "Updated %s -> %s (%s); the service is running the new version.\n", u.version, m.Version, kind)
	return nil
}

// restart restarts the service; the binary is already in place when it
// fails, so the error says so.
func (u *updater) restart(ctx context.Context) error {
	if out, err := u.run(ctx, "systemctl", "restart", serviceName); err != nil {
		return fmt.Errorf("installed, but systemctl restart %s failed: %v: %s", serviceName, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// detectKind is the package format of this install: deb when dpkg says the
// package is installed (binary in /usr/bin), else tar.gz (install.sh).
func (u *updater) detectKind(ctx context.Context) string {
	out, err := u.run(ctx, "dpkg-query", "-W", "-f=${Status}", binName)
	if err == nil && strings.Contains(string(out), "ok installed") {
		return release.KindDeb
	}
	return release.KindTarGz
}

// download saves url to dst and checks it against a: no more than its
// size is read, and the SHA-256 and size must match.
func (u *updater) download(ctx context.Context, url, dst string, a *release.ManifestAsset) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil) //nolint:gosec // the release asset URL GitHub listed; the body is checked against the signed manifest
	if err != nil {
		return err
	}
	resp, err := u.client.Do(req) //nolint:gosec // see the request above
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	limit := a.Size
	if limit <= 0 {
		limit = maxPackageSize
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("larger than the %d bytes the manifest lists", limit)
	}
	return a.Verify(hex.EncodeToString(h.Sum(nil)), n)
}

// installDeb installs the package with apt-get (which also pulls missing
// dependencies) or, without apt, dpkg.
func (u *updater) installDeb(ctx context.Context, file string, force bool) error {
	name, args := "dpkg", []string{"-i", file}
	if _, err := u.lookPath("apt-get"); err == nil {
		name, args = "apt-get", []string{"install", "-y"}
		if force {
			args = append(args, "--reinstall", "--allow-downgrades")
		}
		args = append(args, file)
	}
	fmt.Fprintf(u.stdout, "Installing with %s...\n", name)
	out, err := u.run(ctx, name, args...)
	fmt.Fprint(u.stdout, string(out))
	if err != nil {
		return fmt.Errorf("%s failed: %v", name, err)
	}
	return nil
}

// installTar unpacks the tar.gz into xdir and puts its binary in place of
// the installed one (written next to it, then renamed, so the running
// service keeps its file until the restart). The systemd unit, app-menu
// entry and icons are refreshed where install.sh put them, the login
// notice wherever update-motd is; the polkit rule and the --user drop-in
// are left as they are. unitChanged tells the caller to reload systemd.
func (u *updater) installTar(file, xdir, top string) (unitChanged bool, err error) {
	if err := extractTarGz(file, xdir); err != nil {
		return false, fmt.Errorf("unpacking: %w", err)
	}
	src := filepath.Join(xdir, top)
	bin, err := os.ReadFile(filepath.Join(src, binName))
	if err != nil || len(bin) == 0 {
		return false, fmt.Errorf("the archive has no %s/%s", top, binName)
	}
	sysBin, fsBin, err := u.tarTarget()
	if err != nil {
		return false, err
	}
	if err := replaceFile(fsBin, bin, 0o755); err != nil {
		return false, fmt.Errorf("replacing %s: %w", fsBin, err)
	}
	fmt.Fprintf(u.stdout, "Replaced %s\n", sysBin)

	// Extras only where install.sh put them, and only from files the
	// archive has.
	refresh := func(sys, from string, mode os.FileMode, edit func([]byte) []byte) (bool, error) {
		data, err := os.ReadFile(from)
		if err != nil {
			return false, nil
		}
		if edit != nil {
			data = edit(data)
		}
		if err := replaceFile(u.path(sys), data, mode); err != nil {
			return false, fmt.Errorf("replacing %s: %w", sys, err)
		}
		return true, nil
	}
	if exists(u.path(tarUnitPath)) {
		unitChanged, err = refresh(tarUnitPath, filepath.Join(src, serviceName+".service"), 0o644,
			func(b []byte) []byte { return rewriteFirstWord(b, "ExecStart=", sysBin) })
		if err != nil {
			return false, err
		}
		if unitChanged {
			fmt.Fprintf(u.stdout, "Replaced %s\n", tarUnitPath)
		}
	}
	// The login notice came after install.sh's first versions: put it in
	// wherever install.sh would now (an install.sh unit, update-motd).
	if exists(u.path(tarUnitPath)) && exists(u.path(motdDir)) {
		done, err := refresh(tarMOTDPath, filepath.Join(src, "motd", "90-"+binName), 0o755, nil)
		if err != nil {
			return unitChanged, err
		}
		if done {
			fmt.Fprintf(u.stdout, "Replaced %s\n", tarMOTDPath)
		}
	}
	if exists(u.path(tarDesktopPath)) {
		done, err := refresh(tarDesktopPath, filepath.Join(src, binName+".desktop"), 0o644,
			func(b []byte) []byte { return rewriteFirstWord(b, "Exec=", sysBin) })
		if err != nil {
			return unitChanged, err
		}
		if done {
			for _, icon := range tarIcons {
				sys := tarIconDir + "/" + icon
				if err := os.MkdirAll(filepath.Dir(u.path(sys)), 0o755); err != nil {
					return unitChanged, err
				}
				if _, err := refresh(sys, filepath.Join(src, "icons", "hicolor", filepath.FromSlash(icon)), 0o644, nil); err != nil {
					return unitChanged, err
				}
			}
			fmt.Fprintf(u.stdout, "Replaced %s and its icons\n", tarDesktopPath)
		}
	}
	return unitChanged, nil
}

// tarTarget is the binary a tar.gz install runs: the unit's ExecStart,
// else /usr/local/bin/smartthings-pc-control, else this program. sys is
// the path as the system sees it, fs where to write it (under u.root).
func (u *updater) tarTarget() (sys, fs string, err error) {
	if data, err := os.ReadFile(u.path(tarUnitPath)); err == nil {
		if bin := execStartBinary(data); bin != "" && exists(u.path(bin)) {
			return bin, u.path(bin), nil
		}
	}
	if exists(u.path(tarBinPath)) {
		return tarBinPath, u.path(tarBinPath), nil
	}
	exe, err := u.executable()
	if err != nil {
		return "", "", fmt.Errorf("cannot find the installed binary: %w", err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, exe, nil
}

// path maps a system path under u.root.
func (u *updater) path(p string) string {
	if u.root == "" {
		return p
	}
	return filepath.Join(u.root, filepath.FromSlash(p))
}

// execStartBinary is the program of a unit's ExecStart= line ("" when
// there is none or it is not absolute).
func execStartBinary(unit []byte) string {
	for _, line := range strings.Split(string(unit), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart=")
		if !ok {
			continue
		}
		bin, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
		if strings.HasPrefix(bin, "/") {
			return bin
		}
	}
	return ""
}

// rewriteFirstWord replaces the first word after key on every line that
// starts with key, as install.sh's sed "s|^Key=[^ ]*|Key=$BIN|" does.
func rewriteFirstWord(data []byte, key, value string) []byte {
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		rest, ok := strings.CutPrefix(line, key)
		if !ok {
			continue
		}
		_, tail, hasTail := strings.Cut(rest, " ")
		lines[i] = key + value
		if hasTail {
			lines[i] += " " + tail
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// replaceFile writes data next to dst and renames it over dst, so readers
// see the old or the new file, never half of one.
func replaceFile(dst string, data []byte, mode os.FileMode) error {
	tmp := dst + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, mode) // the umask may have narrowed it
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// extractTarGz unpacks regular files and directories of a release tar.gz
// into dst. Any other entry, an absolute path or one leaving dst is an
// error, and at most maxPackageSize bytes are written.
func extractTarGz(file, dst string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var budget int64 = maxPackageSize
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(hdr.Name)
		if path.IsAbs(name) || strings.Contains(hdr.Name, `\`) || !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("unsafe path %q", hdr.Name)
		}
		// target stays under dst: name is local (no "..", not absolute).
		target := filepath.Join(dst, filepath.FromSlash(name))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, os.FileMode(hdr.Mode)&0o755)
			if err != nil {
				return err
			}
			n, err := io.Copy(out, io.LimitReader(tr, budget+1))
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			if budget -= n; budget < 0 {
				return errors.New("archive is larger than expected")
			}
		default:
			return fmt.Errorf("unexpected entry %q (type %c)", hdr.Name, hdr.Typeflag)
		}
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
