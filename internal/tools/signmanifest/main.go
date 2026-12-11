// Command signmanifest produces and checks the signed update manifest that
// every release of smartthings-pc-control carries (issue #66). It is run by
// .github/workflows/release.yml and by hand for key rotation.
//
//	signmanifest genkey
//	    Prints seed=<base64> and pub=<base64> for a fresh ed25519 keypair.
//	    The seed goes into the UPDATE_SIGNING_KEY GitHub secret (and the
//	    maintainer's backup); the pub is embedded in internal/release.
//
//	signmanifest sign -key <base64 seed | env:NAME> -version <tag>
//	    [-min-version <tag>] [-arch amd64] [-installer Setup.exe]
//	    [-out update.json] <asset files...>
//	    Hashes each asset and writes update.json plus update.json.sig. The
//	    -installer file (#166) goes under its own "installer" key, which
//	    apps from before it ignore.
//
//	signmanifest sign-linux -key <base64 seed | env:NAME> -version <tag>
//	    [-out update-linux.json] <tar.gz and .deb files...>
//	    The Linux client's manifest (#185): update-linux.json plus its .sig,
//	    same key. Arch and kind (deb, tar.gz) come from each file name
//	    (smartthings-pc-control_<ver>_linux_<arch>.tar.gz,
//	    smartthings-pc-control_<ver>_<arch>.deb), whose version must be
//	    -version's.
//
//	signmanifest verify [-pub <base64>] update.json update.json.sig
//	    Verifies the pair (default key: the embedded production key) and
//	    prints the manifest. Exit status 1 on any failure.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "signmanifest:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage: signmanifest genkey | sign -key <seed|env:NAME> -version <tag> [-min-version <tag>] [-arch <arch>] [-installer <setup.exe>] [-out update.json] <files...> | sign-linux -key <seed|env:NAME> -version <tag> [-out update-linux.json] <tar.gz/.deb files...> | verify [-pub <base64>] update.json update.json.sig")

// run dispatches the subcommand; tests call it directly.
func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	switch args[0] {
	case "genkey":
		return genkey(stdout)
	case "sign":
		return sign(args[1:], stdout)
	case "sign-linux":
		return signLinux(args[1:], stdout)
	case "verify":
		return verify(args[1:], stdout)
	default:
		return fmt.Errorf("unknown command %q\n%w", args[0], errUsage)
	}
}

func genkey(stdout io.Writer) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "seed=%s\n", base64.StdEncoding.EncodeToString(priv.Seed()))
	fmt.Fprintf(stdout, "pub=%s\n", base64.StdEncoding.EncodeToString(pub))
	return nil
}

func sign(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	key := fs.String("key", "", "base64 ed25519 seed, or env:NAME to read it from that environment variable")
	version := fs.String("version", "", "release tag the manifest is for (v1.2.3)")
	minVersion := fs.String("min-version", "", "oldest installed version allowed to auto-update (optional)")
	arch := fs.String("arch", "", "GOARCH the assets are built for; empty matches any")
	installer := fs.String("installer", "", "the release's Inno Setup installer (optional, #166)")
	out := fs.String("out", release.ManifestName, "manifest path; the signature is written next to it as <out>.sig")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%v\n%w", err, errUsage)
	}
	files := fs.Args()
	switch {
	case *key == "":
		return fmt.Errorf("-key is required\n%w", errUsage)
	case *version == "":
		return fmt.Errorf("-version is required\n%w", errUsage)
	case len(files) == 0:
		return fmt.Errorf("at least one asset file is required\n%w", errUsage)
	}
	if _, ok := release.ParseVersion(*version); !ok {
		return fmt.Errorf("-version %q is not a release tag like v1.2.3", *version)
	}
	if *minVersion != "" {
		if _, ok := release.ParseVersion(*minVersion); !ok {
			return fmt.Errorf("-min-version %q is not a release tag like v1.2.3", *minVersion)
		}
	}
	priv, err := loadSeed(*key)
	if err != nil {
		return err
	}

	m := &release.Manifest{
		Version:     strings.TrimSpace(*version),
		MinVersion:  strings.TrimSpace(*minVersion),
		PublishedAt: time.Now().UTC().Format(time.RFC3339),
	}
	for _, f := range files {
		a, err := hashAsset(f, *arch)
		if err != nil {
			return err
		}
		m.Assets = append(m.Assets, a)
	}
	if *installer != "" {
		a, err := hashAsset(*installer, *arch)
		if err != nil {
			return err
		}
		m.Installer = &a
	}
	if err := writeSigned(m, priv, *out); err != nil {
		return err
	}
	withInstaller := ""
	if m.Installer != nil {
		withInstaller = " + installer " + m.Installer.Name
	}
	fmt.Fprintf(stdout, "wrote %s and %s.sig (%d asset(s)%s, version %s, pub=%s)\n", *out, *out, len(m.Assets), withInstaller, m.Version,
		base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
	return nil
}

// writeSigned encodes m, signs it and writes out and out.sig.
func writeSigned(m *release.Manifest, priv ed25519.PrivateKey, out string) error {
	data, err := release.EncodeManifest(m)
	if err != nil {
		return err
	}
	sig := release.EncodeSignature(release.Sign(data, priv))
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	return os.WriteFile(out+".sig", sig, 0o644)
}

func signLinux(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("sign-linux", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	key := fs.String("key", "", "base64 ed25519 seed, or env:NAME to read it from that environment variable")
	version := fs.String("version", "", "release tag the manifest is for (v1.3.0)")
	out := fs.String("out", release.LinuxManifestName, "manifest path; the signature is written next to it as <out>.sig")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%v\n%w", err, errUsage)
	}
	files := fs.Args()
	switch {
	case *key == "":
		return fmt.Errorf("-key is required\n%w", errUsage)
	case *version == "":
		return fmt.Errorf("-version is required\n%w", errUsage)
	case len(files) == 0:
		return fmt.Errorf("at least one tar.gz or .deb file is required\n%w", errUsage)
	}
	tag := strings.TrimSpace(*version)
	if _, ok := release.ParseVersion(tag); !ok {
		return fmt.Errorf("-version %q is not a release tag like v1.2.3", tag)
	}
	// Check every name before touching the key, so a packaging mistake
	// reads as one.
	type meta struct{ arch, kind string }
	metas := make([]meta, len(files))
	seen := map[meta]string{}
	for i, f := range files {
		arch, kind, err := linuxAssetMeta(filepath.Base(f), tag)
		if err != nil {
			return err
		}
		mt := meta{arch, kind}
		if prev, dup := seen[mt]; dup {
			return fmt.Errorf("%s and %s are both %s %s", prev, f, kind, arch)
		}
		seen[mt] = f
		metas[i] = mt
	}
	priv, err := loadSeed(*key)
	if err != nil {
		return err
	}
	m := &release.Manifest{
		Version:     tag,
		PublishedAt: time.Now().UTC().Format(time.RFC3339),
	}
	for i, f := range files {
		a, err := hashAsset(f, metas[i].arch)
		if err != nil {
			return err
		}
		a.Kind = metas[i].kind
		m.Assets = append(m.Assets, a)
	}
	if err := writeSigned(m, priv, *out); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s and %s.sig (%d Linux asset(s), version %s, pub=%s)\n", *out, *out, len(m.Assets), m.Version,
		base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
	return nil
}

// linuxAssetMeta reads arch and kind from a Linux release file name as
// packaging/linux/build-tar.sh and build-deb.sh write it for tag. The
// version-less copies (smartthings-pc-control_linux_<arch>.*) are refused:
// the manifest names the files of one version.
func linuxAssetMeta(name, tag string) (arch, kind string, err error) {
	ver := strings.TrimPrefix(tag, "v")
	const prefix = "smartthings-pc-control_"
	rest, ok := strings.CutPrefix(name, prefix+ver+"_")
	if ok {
		if a, ok := strings.CutPrefix(rest, "linux_"); ok {
			if a, ok := strings.CutSuffix(a, ".tar.gz"); ok {
				arch, kind = a, release.KindTarGz
			}
		} else if a, ok := strings.CutSuffix(rest, ".deb"); ok {
			arch, kind = a, release.KindDeb
		}
	}
	switch arch {
	case "amd64", "arm64":
		return arch, kind, nil
	}
	return "", "", fmt.Errorf("%s is not %s%s_linux_<amd64|arm64>.tar.gz or %s%s_<amd64|arm64>.deb", name, prefix, ver, prefix, ver)
}

func verify(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pubB64 := fs.String("pub", release.PublicKeyBase64, "base64 ed25519 public key (default: embedded production key)")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%v\n%w", err, errUsage)
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("verify needs exactly the manifest and its .sig\n%w", errUsage)
	}
	pubRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(*pubB64))
	if err != nil || len(pubRaw) != ed25519.PublicKeySize {
		return fmt.Errorf("-pub is not a base64 %d-byte ed25519 public key", ed25519.PublicKeySize)
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(fs.Arg(1))
	if err != nil {
		return err
	}
	m, err := release.VerifyManifest(data, sig, ed25519.PublicKey(pubRaw))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "OK: %s signed manifest for %s", fs.Arg(0), m.Version)
	if m.MinVersion != "" {
		fmt.Fprintf(stdout, " (min_version %s)", m.MinVersion)
	}
	if m.Installer != nil {
		fmt.Fprintf(stdout, " (installer %s)", m.Installer.Name)
	}
	fmt.Fprintln(stdout)
	stdout.Write(data)
	return nil
}

// loadSeed turns "-key" into a private key: either the base64 seed itself
// or env:NAME naming an environment variable holding it (so the secret never
// appears on a command line or in CI logs).
func loadSeed(spec string) (ed25519.PrivateKey, error) {
	if name, ok := strings.CutPrefix(spec, "env:"); ok {
		spec = os.Getenv(name)
		if strings.TrimSpace(spec) == "" {
			return nil, fmt.Errorf("environment variable %s is empty or unset", name)
		}
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(spec))
	if err != nil {
		return nil, fmt.Errorf("signing key is not valid base64: %v", err)
	}
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("signing key decodes to %d bytes, want a %d-byte ed25519 seed", len(seed), ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// hashAsset computes the manifest entry for one file.
func hashAsset(path, arch string) (release.ManifestAsset, error) {
	f, err := os.Open(path)
	if err != nil {
		return release.ManifestAsset{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return release.ManifestAsset{}, err
	}
	if n == 0 {
		return release.ManifestAsset{}, fmt.Errorf("%s is empty", path)
	}
	return release.ManifestAsset{
		Name:   filepath.Base(path),
		SHA256: hex.EncodeToString(h.Sum(nil)),
		Arch:   strings.TrimSpace(arch),
		Size:   n,
	}, nil
}
