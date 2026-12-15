package release

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeChannel(t *testing.T) {
	for in, want := range map[string]string{
		"pre": ChannelPre, " PRE ": ChannelPre, "Pre": ChannelPre,
		"stable": ChannelStable, "": ChannelStable, "beta": ChannelStable, "prerelease": ChannelStable,
	} {
		if got := NormalizeChannel(in); got != want {
			t.Errorf("NormalizeChannel(%q) = %q, want %q", in, got, want)
		}
	}
}

// #198: what each channel offers to which build. The offer is NewestIn
// and then IsNewer, as the app, the service and the Linux CLI use them.
func TestChannelOffer(t *testing.T) {
	rcOnly := []Info{
		{TagName: "v1.2.8"},
		{TagName: "v1.3.0-rc2", Prerelease: true},
		{TagName: "v1.3.0-rc3", Prerelease: true},
		{TagName: "v1.4.0-rc1", Draft: true},
		{TagName: "edge-v9.0.0"},
	}
	released := append([]Info{{TagName: "v1.3.0"}}, rcOnly...)
	cases := []struct {
		name    string
		list    []Info
		channel string
		current string
		want    string // the offered tag, "" for nothing
	}{
		{"stable on a release", rcOnly, ChannelStable, "v1.2.7", "v1.2.8"},
		{"stable ignores rc", rcOnly, ChannelStable, "v1.2.8", ""},
		{"pre offers rc", rcOnly, ChannelPre, "v1.2.8", "v1.3.0-rc3"},
		{"pre moves rc on", rcOnly, ChannelPre, "v1.3.0-rc2", "v1.3.0-rc3"},
		{"pre offers its release", released, ChannelPre, "v1.3.0-rc3", "v1.3.0"},
		// An rc build switched back to stable keeps its version (v1.2.8 is
		// lower) and moves to the release of its own version once out.
		{"rc on stable, no downgrade", rcOnly, ChannelStable, "v1.3.0-rc2", ""},
		{"rc on stable, unknown channel", rcOnly, "nightly", "v1.3.0-rc2", ""},
		{"rc on stable, own release", released, ChannelStable, "v1.3.0-rc2", "v1.3.0"},
		{"rc on stable, newer rc ignored", rcOnly, ChannelStable, "v1.3.0-rc1", ""},
		// Build metadata names a build (#197): the order is the version's.
		{"+build on pre", rcOnly, ChannelPre, "v1.3.0-rc2+186", "v1.3.0-rc3"},
		{"+build of the same rc", rcOnly, ChannelPre, "v1.3.0-rc3+local", ""},
		{"+build rc on stable", released, ChannelStable, "v1.3.0-rc3+local", "v1.3.0"},
		{"dev build", released, ChannelPre, "dev", ""},
	}
	for _, c := range cases {
		rel := NewestIn(c.list, c.channel)
		got := ""
		if rel != nil && IsNewer(c.current, rel.TagName) {
			got = rel.TagName
		}
		if got != c.want {
			t.Errorf("%s: %s on %s offered %q, want %q", c.name, c.current, c.channel, got, c.want)
		}
	}
	if r := NewestIn([]Info{{TagName: "v1.3.0-rc1", Prerelease: true}}, ChannelStable); r != nil {
		t.Errorf("stable picked a prerelease: %+v", r)
	}
}

func TestNotesSinceIn(t *testing.T) {
	list := []Info{
		{TagName: "v1.2.8"},
		{TagName: "v1.3.0-rc1", Prerelease: true},
		{TagName: "v1.3.0-rc2", Prerelease: true},
		{TagName: "v1.3.0-rc3", Draft: true},
		{TagName: "edge-v1.3.0"},
	}
	for _, c := range []struct{ channel, current, want string }{
		{ChannelStable, "v1.2.7", "v1.2.8"},
		{ChannelPre, "v1.2.7", "v1.3.0-rc2 v1.3.0-rc1 v1.2.8"},
		{ChannelPre, "v1.3.0-rc1", "v1.3.0-rc2"},
		{ChannelPre, "v1.3.0-rc1+9", "v1.3.0-rc2"},
		{ChannelStable, "v1.3.0-rc1", ""},
		{"", "v1.2.7", "v1.2.8"},
	} {
		if got := strings.Join(tags(NotesSinceIn(list, c.current, c.channel)), " "); got != c.want {
			t.Errorf("NotesSinceIn(%q, %q) = %q, want %q", c.current, c.channel, got, c.want)
		}
	}
}

func TestFetchIn(t *testing.T) {
	body := `[{"tag_name":"v1.3.0-rc1","prerelease":true},{"tag_name":"edge-v2.0.0"}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	defer srv.Close()
	ctx := context.Background()
	rel, list, err := FetchIn(ctx, nil, srv.URL, ChannelPre)
	if err != nil || rel.TagName != "v1.3.0-rc1" || len(list) != 2 {
		t.Fatalf("FetchIn(pre) = %+v, %d, %v", rel, len(list), err)
	}
	if _, _, err := FetchIn(ctx, nil, srv.URL, ChannelStable); !errors.Is(err, ErrNoRelease) {
		t.Errorf("FetchIn(stable) without a release: err = %v", err)
	}
}
