package stapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// The extensions block (#186) is there only while an add-on has one: the
// Windows client's document (no Deps.Extensions) keeps its shape, and an
// add-on never turns up in features.
func TestStatusExtensions(t *testing.T) {
	cases := []struct {
		name string
		ext  func() map[string]any
		want string // "" leaves the key out
	}{
		{"no hook", nil, ""},
		{"empty", func() map[string]any { return map[string]any{} }, ""},
		{"proxmox", func() map[string]any {
			return map[string]any{"proxmox": map[string]int{"running": 2, "total": 5}}
		}, `"extensions":{"proxmox":{"running":2,"total":5}}`},
	}
	for _, c := range cases {
		cfg := config.Default().WithDefaults()
		s := newTestServer(t, cfg)
		s.d.Extensions = c.ext
		b, err := json.Marshal(s.BuildStatus(cfg))
		if err != nil {
			t.Fatal(err)
		}
		got := string(b)
		switch {
		case c.want == "" && strings.Contains(got, `"extensions"`):
			t.Errorf("%s: extensions in %s", c.name, got)
		case c.want != "" && !strings.Contains(got, c.want):
			t.Errorf("%s: want %s in %s", c.name, c.want, got)
		}
		if strings.Contains(got, `"proxmox"]`) || strings.Contains(got, `"proxmox",`) {
			t.Errorf("%s: proxmox listed as a feature: %s", c.name, got)
		}
		// The power.stopping push reads it too.
		if b2, _ := json.Marshal(s.StoppingStatus(cfg)); c.want != "" && !strings.Contains(string(b2), c.want) {
			t.Errorf("%s: stopping status lacks it: %s", c.name, b2)
		}
	}
}
