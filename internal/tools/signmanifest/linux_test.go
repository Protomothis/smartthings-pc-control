package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

func TestSignLinuxRoundTrip(t *testing.T) {
	seed, pub := genkeyOutput(t)
	dir := t.TempDir()
	names := []string{
		"smartthings-pc-control_1.3.0_linux_amd64.tar.gz",
		"smartthings-pc-control_1.3.0_linux_arm64.tar.gz",
		"smartthings-pc-control_1.3.0_amd64.deb",
		"smartthings-pc-control_1.3.0_arm64.deb",
	}
	var files []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("payload of "+n), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
	}
	out := filepath.Join(dir, release.LinuxManifestName)
	t.Setenv("TEST_SIGNING_KEY", seed)
	var stdout bytes.Buffer
	if err := run(append([]string{"sign-linux", "-key", "env:TEST_SIGNING_KEY", "-version", "v1.3.0", "-out", out}, files...), &stdout); err != nil {
		t.Fatalf("sign-linux: %v", err)
	}
	data, _ := os.ReadFile(out)
	sig, _ := os.ReadFile(out + ".sig")
	pubRaw, _ := base64.StdEncoding.DecodeString(pub)
	m, err := release.VerifyManifest(data, sig, ed25519.PublicKey(pubRaw))
	if err != nil {
		t.Fatalf("VerifyManifest: %v", err)
	}
	for _, tc := range []struct{ arch, kind, name string }{
		{"amd64", release.KindTarGz, names[0]},
		{"arm64", release.KindTarGz, names[1]},
		{"amd64", release.KindDeb, names[2]},
		{"arm64", release.KindDeb, names[3]},
	} {
		a, ok := m.AssetForKind(tc.arch, tc.kind)
		if !ok || a.Name != tc.name || a.Size != int64(len("payload of "+tc.name)) {
			t.Errorf("%s %s = %+v %v", tc.arch, tc.kind, a, ok)
		}
	}
	// Every asset carries a kind: AssetForKind never matches one without.
	for _, a := range m.Assets {
		if a.Kind == "" {
			t.Errorf("asset without kind: %+v", a)
		}
	}
	if err := run([]string{"verify", "-pub", pub, out, out + ".sig"}, &stdout); err != nil {
		t.Errorf("verify: %v", err)
	}
	tampered := bytes.Replace(data, []byte(`"arm64"`), []byte(`"amd64"`), 1)
	tPath := filepath.Join(dir, "tampered.json")
	os.WriteFile(tPath, tampered, 0o644)
	if err := run([]string{"verify", "-pub", pub, tPath, out + ".sig"}, &stdout); err == nil {
		t.Error("tampered Linux manifest verified")
	}
}

func TestSignLinuxRejectsNames(t *testing.T) {
	seed, _ := genkeyOutput(t)
	dir := t.TempDir()
	for _, n := range []string{
		"smartthings-pc-control_linux_amd64.tar.gz", // version-less copy
		"smartthings-pc-control_1.2.9_amd64.deb",    // other version
		"smartthings-pc-control_1.3.0_linux_386.tar.gz",
		"smartthings-pc-control_1.3.0_linux_amd64.deb",
		"smartthings-pc-control.exe",
		"SHA256SUMS",
	} {
		p := filepath.Join(dir, n)
		os.WriteFile(p, []byte("x"), 0o644)
		err := run([]string{"sign-linux", "-key", seed, "-version", "v1.3.0", "-out", filepath.Join(dir, "m.json"), p}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), n) {
			t.Errorf("%s: err = %v", n, err)
		}
	}
	// Two files of the same arch and kind.
	a := filepath.Join(dir, "smartthings-pc-control_1.3.0_amd64.deb")
	b := filepath.Join(dir, "sub", "smartthings-pc-control_1.3.0_amd64.deb")
	os.MkdirAll(filepath.Dir(b), 0o755)
	os.WriteFile(a, []byte("a"), 0o644)
	os.WriteFile(b, []byte("b"), 0o644)
	if err := run([]string{"sign-linux", "-key", seed, "-version", "v1.3.0", a, b}, &bytes.Buffer{}); err == nil {
		t.Error("duplicate arch/kind accepted")
	}
}
