package stapi

import (
	"net/http"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// A client without the desktop features (the Linux client, #185) answers
// 501 unsupported for them — the driver's "not supported on this PC" —
// lists its own features, and still calls an unknown name unknown.
func TestSupportsAndFeatures(t *testing.T) {
	cfg := config.Config{Secret: "s3cret", Media: config.MediaConfig{Enabled: true}}
	l := newLiveServer(t, cfg)
	unsupported := map[string]bool{"lock": true, "awake": true, "volume": true, "preset": true, "notify": true}
	l.d.Supports = func(name string) bool { return !unsupported[name] }
	l.d.Features = func(status.Battery, config.Config) []string { return []string{} }

	for _, body := range []string{`{"command":"lock"}`, `{"command":"awake"}`, `{"command":"volume","value":3}`, `{"command":"preset","value":1}`} {
		w := l.do(t, "POST", "/st/v1/command", "10.0.0.20", "s3cret", body)
		if w.Code != http.StatusNotImplemented || decodeJSON(t, w)["error"] != "unsupported" {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if w := l.do(t, "POST", "/st/v1/notify", "10.0.0.20", "s3cret", `{"title":"a","text":"b"}`); w.Code != http.StatusNotImplemented {
		t.Errorf("notify: %d %s", w.Code, w.Body.String())
	}
	if w := l.do(t, "POST", "/st/v1/command", "10.0.0.20", "s3cret", `{"command":"bogus"}`); w.Code != http.StatusBadRequest {
		t.Errorf("unknown command: %d", w.Code)
	}
	if f := l.BuildStatus(cfg).Features; f == nil || len(f) != 0 {
		t.Errorf("features = %#v, want []", f)
	}
}
