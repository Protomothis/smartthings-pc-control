package release

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func linuxManifest() *Manifest {
	return &Manifest{
		Version:     "v1.3.0",
		PublishedAt: "2026-12-11T00:00:00Z",
		Assets: []ManifestAsset{
			{Name: "smartthings-pc-control_1.3.0_linux_amd64.tar.gz", SHA256: strings.Repeat("a", 64), Arch: "amd64", Size: 1, Kind: KindTarGz},
			{Name: "smartthings-pc-control_1.3.0_linux_arm64.tar.gz", SHA256: strings.Repeat("b", 64), Arch: "arm64", Size: 1, Kind: KindTarGz},
			{Name: "smartthings-pc-control_1.3.0_amd64.deb", SHA256: strings.Repeat("c", 64), Arch: "amd64", Size: 1, Kind: KindDeb},
			{Name: "smartthings-pc-control_1.3.0_arm64.deb", SHA256: strings.Repeat("d", 64), Arch: "arm64", Size: 1, Kind: KindDeb},
		},
	}
}

func TestAssetForKind(t *testing.T) {
	m := linuxManifest()
	for _, tc := range []struct{ arch, kind, want string }{
		{"amd64", KindDeb, "smartthings-pc-control_1.3.0_amd64.deb"},
		{"arm64", KindDeb, "smartthings-pc-control_1.3.0_arm64.deb"},
		{"amd64", KindTarGz, "smartthings-pc-control_1.3.0_linux_amd64.tar.gz"},
		{"arm64", KindTarGz, "smartthings-pc-control_1.3.0_linux_arm64.tar.gz"},
		{"386", KindDeb, ""},
		{"amd64", "rpm", ""},
		{"amd64", "", ""},
	} {
		a, ok := m.AssetForKind(tc.arch, tc.kind)
		got := ""
		if ok {
			got = a.Name
		}
		if got != tc.want {
			t.Errorf("AssetForKind(%s, %s) = %q, want %q", tc.arch, tc.kind, got, tc.want)
		}
	}
	// A Windows manifest has no kinds: nothing for the Linux updater.
	if a, ok := sampleManifest().AssetForKind("amd64", KindTarGz); ok {
		t.Errorf("update.json asset matched a kind: %+v", a)
	}
	if _, ok := (*Manifest)(nil).AssetForKind("amd64", KindDeb); ok {
		t.Error("nil manifest matched")
	}
}

// update.json stays as it was: Kind is never written for Windows assets.
func TestWindowsManifestHasNoKind(t *testing.T) {
	data, err := EncodeManifest(sampleManifest())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"kind"`)) {
		t.Errorf("update.json carries a kind key:\n%s", data)
	}
}

func TestFetchLinuxManifest(t *testing.T) {
	pub, priv := testKey(t)
	data, sig := signed(t, linuxManifest(), priv)
	tampered := bytes.Replace(data, []byte(strings.Repeat("c", 64)), []byte(strings.Repeat("e", 64)), 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/m":
			w.Write(data)
		case "/t":
			w.Write(tampered)
		case "/s":
			w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	rel := func(man string) *Info {
		return &Info{TagName: "v1.3.0", Assets: []Asset{
			{Name: LinuxManifestName, DownloadURL: srv.URL + man},
			{Name: LinuxManifestSigName, DownloadURL: srv.URL + "/s"},
		}}
	}
	ctx := context.Background()
	m, err := FetchSignedManifest(ctx, nil, rel("/m"), LinuxManifestName, LinuxManifestSigName, pub)
	if err != nil {
		t.Fatalf("FetchSignedManifest: %v", err)
	}
	if a, ok := m.AssetForKind("arm64", KindDeb); !ok || a.SHA256 != strings.Repeat("d", 64) {
		t.Errorf("arm64 deb = %+v %v", a, ok)
	}
	if _, err := FetchSignedManifest(ctx, nil, rel("/t"), LinuxManifestName, LinuxManifestSigName, pub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("tampered manifest: err = %v", err)
	}
	// The production key does not know the test key.
	if _, err := FetchLinuxManifest(ctx, nil, rel("/m")); !errors.Is(err, ErrBadSignature) {
		t.Errorf("production key accepted test signature: err = %v", err)
	}
	// update.json names are not the Linux ones.
	if _, err := FetchManifest(ctx, nil, rel("/m")); !errors.Is(err, ErrNoManifest) {
		t.Errorf("FetchManifest read the Linux manifest: err = %v", err)
	}
}

func TestNewestPre(t *testing.T) {
	list := []Info{
		{TagName: "v1.2.8"},
		{TagName: "v1.3.0-rc2", Prerelease: true},
		{TagName: "v1.3.0-rc10", Prerelease: true},
		{TagName: "v1.4.0-rc1", Draft: true},
		{TagName: "edge-v9.0.0"},
	}
	if r := NewestPre(list); r == nil || r.TagName != "v1.3.0-rc10" {
		t.Errorf("NewestPre = %+v", r)
	}
	if r := Newest(list); r == nil || r.TagName != "v1.2.8" {
		t.Errorf("Newest = %+v", r)
	}
	list = append(list, Info{TagName: "v1.3.0"})
	if r := NewestPre(list); r == nil || r.TagName != "v1.3.0" {
		t.Errorf("release beats its rc: %+v", r)
	}
	if r := NewestPre([]Info{{TagName: "edge-v1.0.0"}}); r != nil {
		t.Errorf("edge release picked: %+v", r)
	}
}

func TestFetchTag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tags/v1.3.0":
			w.Write([]byte(`{"tag_name":"v1.3.0","assets":[{"name":"a","browser_download_url":"u"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	rel, err := FetchTag(ctx, nil, srv.URL+"/tags/", "v1.3.0")
	if err != nil || rel.TagName != "v1.3.0" || len(rel.Assets) != 1 {
		t.Fatalf("FetchTag = %+v, %v", rel, err)
	}
	if _, err := FetchTag(ctx, nil, srv.URL+"/tags/", "v1.9.9"); err == nil {
		t.Error("missing tag: no error")
	}
	for _, bad := range []string{"edge-v1.0.0", "1.3.0", "v1.3", "../x"} {
		if _, err := FetchTag(ctx, nil, srv.URL+"/tags/", bad); err == nil {
			t.Errorf("FetchTag(%q): no error", bad)
		}
	}
}
