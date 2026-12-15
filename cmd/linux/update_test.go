package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

// tarFile is one entry of a test archive.
type tarFile struct {
	name string
	body string
	mode int64
	typ  byte
}

func makeTarGz(t *testing.T, files []tarFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		typ := f.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		mode := f.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr := &tar.Header{Name: f.name, Mode: mode, Size: int64(len(f.body)), Typeflag: typ}
		if typ != tar.TypeReg {
			hdr.Size = 0
		}
		if typ == tar.TypeSymlink {
			hdr.Linkname = "/etc/passwd"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			tw.Write([]byte(f.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// releaseTarGz is a v1.3.1 amd64 tar.gz laid out as build-tar.sh writes it.
func releaseTarGz(t *testing.T) []byte {
	top := "smartthings-pc-control_1.3.1_linux_amd64/"
	return makeTarGz(t, []tarFile{
		{name: top, typ: tar.TypeDir, mode: 0o755},
		{name: top + "smartthings-pc-control", body: "NEW BINARY", mode: 0o755},
		{name: top + "install.sh", body: "#!/bin/sh\n", mode: 0o755},
		{name: top + "smartthings-pc-control.service", body: "[Service]\nExecStart=/usr/local/bin/smartthings-pc-control run\nNEW UNIT\n"},
		{name: top + "smartthings-pc-control.desktop", body: "[Desktop Entry]\nExec=smartthings-pc-control open\nNEW DESKTOP\n"},
		{name: top + "icons/hicolor/scalable/apps/smartthings-pc-control.svg", body: "<svg/>"},
		{name: top + "icons/hicolor/48x48/apps/smartthings-pc-control.png", body: "PNG48"},
		{name: top + "motd/90-smartthings-pc-control", body: "#!/bin/sh\nNEW MOTD\n", mode: 0o755},
	})
}

// fakeGitHub serves a release list, one release by tag, the signed Linux
// manifest and the packages.
type fakeGitHub struct {
	*httptest.Server
	pub       ed25519.PublicKey
	packages  map[string][]byte // served bodies by asset name
	manifest  []byte
	sig       []byte
	pkgHits   atomic.Int32
	noLinuxMf bool
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGitHub{pub: pub, packages: map[string][]byte{
		"smartthings-pc-control_1.3.1_linux_amd64.tar.gz": releaseTarGz(t),
		"smartthings-pc-control_1.3.1_amd64.deb":          []byte("DEB PACKAGE 1.3.1"),
	}}
	m := &release.Manifest{Version: "v1.3.1", PublishedAt: "2026-12-11T00:00:00Z"}
	for name, body := range g.packages {
		sum := sha256.Sum256(body)
		kind := release.KindDeb
		if strings.HasSuffix(name, ".tar.gz") {
			kind = release.KindTarGz
		}
		m.Assets = append(m.Assets, release.ManifestAsset{Name: name, SHA256: hex.EncodeToString(sum[:]), Arch: "amd64", Size: int64(len(body)), Kind: kind})
	}
	g.manifest, _ = release.EncodeManifest(m)
	g.sig = release.EncodeSignature(release.Sign(g.manifest, priv))

	mux := http.NewServeMux()
	mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]release.Info{
			{TagName: "edge-v9.9.9"},
			{TagName: "v1.4.0-rc1", Prerelease: true, Assets: g.assets()},
			g.release("v1.3.1"),
			{TagName: "v1.3.0"},
		})
	})
	mux.HandleFunc("/tags/", func(w http.ResponseWriter, r *http.Request) {
		tag := strings.TrimPrefix(r.URL.Path, "/tags/")
		if tag != "v1.3.1" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(g.release(tag))
	})
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/dl/")
		switch name {
		case release.LinuxManifestName:
			w.Write(g.manifest)
		case release.LinuxManifestSigName:
			w.Write(g.sig)
		default:
			body, ok := g.packages[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			g.pkgHits.Add(1)
			w.Write(body)
		}
	})
	g.Server = httptest.NewServer(mux)
	t.Cleanup(g.Close)
	return g
}

func (g *fakeGitHub) assets() []release.Asset {
	var out []release.Asset
	names := []string{release.LinuxManifestName, release.LinuxManifestSigName}
	if g.noLinuxMf {
		names = nil
	}
	for name := range g.packages {
		names = append(names, name)
	}
	for _, n := range names {
		out = append(out, release.Asset{Name: n, DownloadURL: g.URL + "/dl/" + n})
	}
	return out
}

func (g *fakeGitHub) release(tag string) release.Info {
	return release.Info{TagName: tag, HTMLURL: "https://x/" + tag, Assets: g.assets()}
}

// fakeCmds records the commands the updater runs and answers them.
type fakeCmds struct {
	mu       sync.Mutex
	calls    []string
	dpkg     string           // dpkg-query output; "" fails
	inactive bool             // systemctl is-active fails
	fail     map[string]error // by program name
	onRun    func(args []string)
}

func (f *fakeCmds) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	if f.onRun != nil {
		f.onRun(append([]string{name}, args...))
	}
	if err := f.fail[name]; err != nil {
		return []byte("boom"), err
	}
	switch name {
	case "dpkg-query":
		if f.dpkg == "" {
			return nil, errors.New("exit status 1")
		}
		return []byte(f.dpkg), nil
	case "systemctl":
		if len(args) > 0 && args[0] == "is-active" && f.inactive {
			return nil, errors.New("exit status 3")
		}
	}
	return nil, nil
}

func (f *fakeCmds) joined() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, "\n")
}

// testUpdater points an updater at g, with cmds as the system and root as
// the file system.
func testUpdater(t *testing.T, g *fakeGitHub, cmds *fakeCmds, root string) (*updater, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var out, errOut bytes.Buffer
	u := &updater{
		version:    "v1.3.0",
		goos:       "linux",
		arch:       "amd64",
		client:     g.Client(),
		listURL:    g.URL + "/list",
		tagURL:     g.URL + "/tags/",
		pub:        g.pub,
		run:        cmds.run,
		lookPath:   func(string) (string, error) { return "/usr/bin/apt-get", nil },
		isRoot:     func() bool { return true },
		executable: func() (string, error) { return "", errors.New("no executable in tests") },
		root:       root,
		tmpDir:     t.TempDir(),
		stdout:     &out,
		stderr:     &errOut,
	}
	return u, &out, &errOut
}

// tarRoot is a file system with a tar.gz install of v1.3.0 in it.
func tarRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(p, body string, mode os.FileMode) {
		full := filepath.Join(root, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(tarBinPath, "OLD BINARY", 0o755)
	write(tarUnitPath, "[Service]\nExecStart=/usr/local/bin/smartthings-pc-control run\nOLD UNIT\n", 0o644)
	write(tarDesktopPath, "Exec=/usr/local/bin/smartthings-pc-control open\nOLD\n", 0o644)
	os.MkdirAll(filepath.Join(root, filepath.FromSlash(motdDir)), 0o755) // update-motd, no notice yet
	return root
}

func readRoot(t *testing.T, root, p string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUpdateCheck(t *testing.T) {
	g := newFakeGitHub(t)
	for _, tc := range []struct {
		name    string
		version string
		args    []string
		code    int
		want    string
	}{
		{"newer release", "v1.3.0", []string{"--check"}, exitUpdateAvailable, "Update available: sudo smartthings-pc-control update\n"},
		{"up to date", "v1.3.1", []string{"--check"}, 0, "Up to date."},
		{"rc sees its release", "v1.3.1-rc2", []string{"--check"}, exitUpdateAvailable, "Latest:    v1.3.1"},
		{"prerelease", "v1.3.1", []string{"--check", "--pre"}, exitUpdateAvailable, "v1.4.0-rc1 (prerelease)"},
		{"pinned", "v1.3.0", []string{"--check", "--version", "1.3.1"}, exitUpdateAvailable, "update --version v1.3.1"},
		{"dev build", "dev", []string{"--check"}, 0, "not a release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmds := &fakeCmds{}
			u, out, errOut := testUpdater(t, g, cmds, "")
			u.version = tc.version
			u.isRoot = func() bool { return false } // --check needs no root
			if code := runUpdate(context.Background(), u, tc.args); code != tc.code {
				t.Errorf("exit %d, want %d; stderr %q", code, tc.code, errOut.String())
			}
			if !strings.Contains(out.String(), tc.want) {
				t.Errorf("output %q lacks %q", out.String(), tc.want)
			}
			if cmds.joined() != "" {
				t.Errorf("--check ran %q", cmds.joined())
			}
		})
	}
}

func TestUpdateNeedsRoot(t *testing.T) {
	g := newFakeGitHub(t)
	u, _, errOut := testUpdater(t, g, &fakeCmds{}, "")
	u.isRoot = func() bool { return false }
	if code := runUpdate(context.Background(), u, nil); code != 1 {
		t.Errorf("exit %d", code)
	}
	if !strings.Contains(errOut.String(), "sudo smartthings-pc-control update") {
		t.Errorf("stderr %q", errOut.String())
	}
	if g.pkgHits.Load() != 0 {
		t.Error("downloaded without root")
	}
}

func TestUpdateDeb(t *testing.T) {
	g := newFakeGitHub(t)
	var installed []byte
	cmds := &fakeCmds{dpkg: "install ok installed"}
	cmds.onRun = func(argv []string) {
		if argv[0] == "apt-get" {
			installed, _ = os.ReadFile(argv[len(argv)-1])
		}
	}
	u, out, errOut := testUpdater(t, g, cmds, "")
	if code := runUpdate(context.Background(), u, nil); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if string(installed) != "DEB PACKAGE 1.3.1" {
		t.Errorf("apt-get got %q", installed)
	}
	got := cmds.joined()
	for _, want := range []string{"dpkg-query -W -f=${Status} smartthings-pc-control", "apt-get install -y ", "systemctl is-active --quiet smartthings-pc-control"} {
		if !strings.Contains(got, want) {
			t.Errorf("commands %q lack %q", got, want)
		}
	}
	// postinst restarted the running service; no second restart.
	if strings.Contains(got, "systemctl restart") {
		t.Errorf("restarted twice: %q", got)
	}
	if !strings.Contains(out.String(), "Updated v1.3.0 -> v1.3.1 (deb)") {
		t.Errorf("output %q", out.String())
	}
	// The download is gone afterwards.
	if left, _ := os.ReadDir(u.tmpDir); len(left) != 0 {
		t.Errorf("temp dir keeps %v", left)
	}

	// Without apt: dpkg -i, and a stopped service is started.
	cmds = &fakeCmds{dpkg: "install ok installed", inactive: true}
	u, _, errOut = testUpdater(t, g, cmds, "")
	u.lookPath = func(string) (string, error) { return "", errors.New("not found") }
	if code := runUpdate(context.Background(), u, nil); code != 0 {
		t.Fatalf("dpkg: exit %d: %s", code, errOut.String())
	}
	if got := cmds.joined(); !strings.Contains(got, "dpkg -i ") || !strings.Contains(got, "systemctl restart smartthings-pc-control") {
		t.Errorf("dpkg path ran %q", got)
	}
}

func TestUpdateTar(t *testing.T) {
	g := newFakeGitHub(t)
	root := tarRoot(t)
	cmds := &fakeCmds{} // dpkg-query fails: not a .deb install
	u, out, errOut := testUpdater(t, g, cmds, root)
	u.stateDir = defaultPaths.State
	notice := u.path(u.stateDir)
	os.MkdirAll(notice, 0o700)
	if err := writeUpdateNotice(notice, "v1.3.1", "v1.3.0"); err != nil {
		t.Fatal(err)
	}
	if code := runUpdate(context.Background(), u, nil); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if noticeExists(notice) {
		t.Error("the login update notice survived the update")
	}
	if got := readRoot(t, root, tarBinPath); got != "NEW BINARY" {
		t.Errorf("binary = %q", got)
	}
	if got := readRoot(t, root, tarUnitPath); !strings.Contains(got, "ExecStart=/usr/local/bin/smartthings-pc-control run\nNEW UNIT") {
		t.Errorf("unit = %q", got)
	}
	if got := readRoot(t, root, tarDesktopPath); !strings.Contains(got, "Exec=/usr/local/bin/smartthings-pc-control open\nNEW DESKTOP") {
		t.Errorf("desktop = %q", got)
	}
	if got := readRoot(t, root, tarMOTDPath); got != "#!/bin/sh\nNEW MOTD\n" {
		t.Errorf("login notice script = %q", got)
	}
	if got := readRoot(t, root, tarIconDir+"/48x48/apps/smartthings-pc-control.png"); got != "PNG48" {
		t.Errorf("icon = %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(tarBinPath+".new"))); err == nil {
		t.Error("left the .new file behind")
	}
	got := cmds.joined()
	reload, restart := strings.Index(got, "systemctl daemon-reload"), strings.Index(got, "systemctl restart smartthings-pc-control")
	if reload < 0 || restart < reload {
		t.Errorf("commands %q: want daemon-reload then restart", got)
	}
	if !strings.Contains(out.String(), "(tar.gz)") {
		t.Errorf("output %q", out.String())
	}
}

// Nothing is installed from a manifest or package that does not check out.
func TestUpdateRefusesBadInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		spoil  func(g *fakeGitHub)
		want   string
		noDown bool
	}{
		{"tampered manifest", func(g *fakeGitHub) {
			g.manifest = bytes.Replace(g.manifest, []byte(`"v1.3.1"`), []byte(`"v1.3.2"`), 1)
		}, "signature", true},
		{"signature by another key", func(g *fakeGitHub) {
			_, other, _ := ed25519.GenerateKey(rand.Reader)
			g.sig = release.EncodeSignature(release.Sign(g.manifest, other))
		}, "signature", true},
		{"no Linux manifest", func(g *fakeGitHub) { g.noLinuxMf = true }, "no signed Linux manifest", true},
		{"package differs from manifest", func(g *fakeGitHub) {
			g.packages["smartthings-pc-control_1.3.1_linux_amd64.tar.gz"] = bytes.Repeat([]byte("x"), len(g.packages["smartthings-pc-control_1.3.1_linux_amd64.tar.gz"]))
		}, "sha256", false},
		{"package larger than manifest", func(g *fakeGitHub) {
			g.packages["smartthings-pc-control_1.3.1_linux_amd64.tar.gz"] = append(g.packages["smartthings-pc-control_1.3.1_linux_amd64.tar.gz"], 'x')
		}, "larger", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newFakeGitHub(t)
			tc.spoil(g)
			root := tarRoot(t)
			cmds := &fakeCmds{}
			u, _, errOut := testUpdater(t, g, cmds, root)
			if code := runUpdate(context.Background(), u, nil); code != 1 {
				t.Fatalf("exit %d, want 1", code)
			}
			if !strings.Contains(errOut.String(), tc.want) {
				t.Errorf("stderr %q lacks %q", errOut.String(), tc.want)
			}
			if tc.noDown && g.pkgHits.Load() != 0 {
				t.Error("downloaded a package before the manifest verified")
			}
			if got := readRoot(t, root, tarBinPath); got != "OLD BINARY" {
				t.Errorf("binary replaced: %q", got)
			}
			if strings.Contains(cmds.joined(), "systemctl") {
				t.Errorf("ran %q", cmds.joined())
			}
		})
	}
}

func TestUpdateNotNewerNeedsForce(t *testing.T) {
	g := newFakeGitHub(t)
	root := tarRoot(t)
	cmds := &fakeCmds{}
	u, out, _ := testUpdater(t, g, cmds, root)
	u.version = "v1.3.1"
	if code := runUpdate(context.Background(), u, nil); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out.String(), "Already at v1.3.1") || g.pkgHits.Load() != 0 {
		t.Errorf("output %q, downloads %d", out.String(), g.pkgHits.Load())
	}
	if code := runUpdate(context.Background(), u, []string{"--force"}); code != 0 {
		t.Fatalf("--force: exit %d", code)
	}
	if got := readRoot(t, root, tarBinPath); got != "NEW BINARY" {
		t.Errorf("--force did not reinstall: %q", got)
	}
}

func TestDetectKind(t *testing.T) {
	for _, tc := range []struct {
		dpkg string
		want string
	}{
		{"install ok installed", release.KindDeb},
		{"deinstall ok config-files", release.KindTarGz}, // removed, config kept
		{"", release.KindTarGz},                          // no dpkg, or not known to it
	} {
		u := &updater{run: (&fakeCmds{dpkg: tc.dpkg}).run}
		if got := u.detectKind(context.Background()); got != tc.want {
			t.Errorf("dpkg %q: %s, want %s", tc.dpkg, got, tc.want)
		}
	}
}

func TestTarTargetFallsBackToExecutable(t *testing.T) {
	root := t.TempDir() // no unit, no /usr/local/bin binary
	exe := filepath.Join(t.TempDir(), "smartthings-pc-control")
	os.WriteFile(exe, []byte("OLD"), 0o755)
	u := &updater{root: root, executable: func() (string, error) { return exe, nil }}
	sys, fs, err := u.tarTarget()
	if err != nil {
		t.Fatal(err)
	}
	if real, _ := filepath.EvalSymlinks(exe); sys != real || fs != real {
		t.Errorf("target = %q, %q, want %q", sys, fs, exe)
	}
	// A unit pointing elsewhere wins over /usr/local/bin.
	root = tarRoot(t)
	other := "/opt/stpc/smartthings-pc-control"
	os.MkdirAll(filepath.Join(root, "opt", "stpc"), 0o755)
	os.WriteFile(filepath.Join(root, "opt", "stpc", "smartthings-pc-control"), []byte("OLD"), 0o755)
	os.WriteFile(filepath.Join(root, filepath.FromSlash(tarUnitPath)), []byte("ExecStart="+other+" run\n"), 0o644)
	u.root = root
	if sys, _, _ := u.tarTarget(); sys != other {
		t.Errorf("unit target = %q, want %q", sys, other)
	}
}

func TestExtractTarGzRejectsUnsafeEntries(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry tarFile
	}{
		{"parent", tarFile{name: "../evil", body: "x"}},
		{"nested parent", tarFile{name: "a/../../evil", body: "x"}},
		{"absolute", tarFile{name: "/etc/evil", body: "x"}},
		{"symlink", tarFile{name: "link", typ: tar.TypeSymlink}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "a.tar.gz")
			os.WriteFile(file, makeTarGz(t, []tarFile{tc.entry}), 0o644)
			if err := extractTarGz(file, filepath.Join(dir, "x")); err == nil {
				t.Error("accepted")
			}
			if _, err := os.Stat(filepath.Join(dir, "evil")); err == nil {
				t.Error("wrote outside the target")
			}
		})
	}
}

func TestRewriteFirstWord(t *testing.T) {
	in := "[Service]\nExecStart=/usr/local/bin/x run --flag\nExecStartPre=/bin/true\n"
	got := string(rewriteFirstWord([]byte(in), "ExecStart=", "/opt/y"))
	want := "[Service]\nExecStart=/opt/y run --flag\nExecStartPre=/bin/true\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := execStartBinary([]byte(want)); got != "/opt/y" {
		t.Errorf("execStartBinary = %q", got)
	}
}

// The "no signed Linux manifest" note is only for a release this run would
// install: an older stable seen from an rc is not offered, so no note.
func TestUpdateCheckManifestNote(t *testing.T) {
	g := newFakeGitHub(t)
	g.noLinuxMf = true
	for _, tc := range []struct {
		name    string
		version string
		args    []string
		note    bool
	}{
		{"newer without manifest", "v1.3.0", []string{"--check"}, true},
		{"older stable from an rc", "v1.4.0-rc1", []string{"--check"}, false},
		{"up to date", "v1.3.1", []string{"--check"}, false},
		{"pinned", "v1.3.1", []string{"--check", "--version", "1.3.1"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, out, _ := testUpdater(t, g, &fakeCmds{}, "")
			u.version = tc.version
			u.isRoot = func() bool { return false }
			runUpdate(context.Background(), u, tc.args)
			if got := strings.Contains(out.String(), "no signed Linux manifest"); got != tc.note {
				t.Errorf("note shown %v, want %v:\n%s", got, tc.note, out.String())
			}
		})
	}
}
