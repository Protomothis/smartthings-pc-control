package core

import (
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/wolscan"
)

// EmitStarted emits power.started with version, the boot time and the
// public IP ("-" when the lookup fails). It blocks on the lookup (3s
// timeout), so callers run it in its own goroutine. externalIP is
// wolscan.ExternalIP when nil.
func EmitStarted(emit EmitFunc, version string, boot time.Time, externalIP func() string) {
	if externalIP == nil {
		externalIP = wolscan.ExternalIP
	}
	ip := externalIP()
	if ip == "" {
		ip = "-"
	}
	if version == "" {
		version = "dev"
	}
	emit("power", "started", map[string]string{
		"version":     version,
		"boot_time":   boot.Format("2006-01-02 15:04:05"),
		"external_ip": ip,
	})
}
