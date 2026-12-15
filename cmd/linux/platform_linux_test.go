//go:build linux

package main

import (
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// The driver switches to the server profile on platform "linux" (#185);
// stapi takes it from runtime.GOOS, so this holds only for a Linux build.
func TestStatusPlatformIsLinux(t *testing.T) {
	a := newTestAgent(t, newFakePlatform(), config.Config{})
	if p := a.st.BuildStatus(a.config()).Platform; p != "linux" {
		t.Errorf("platform = %q, want linux", p)
	}
}
