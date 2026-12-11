//go:build !windows && !linux

package telemetry

import "github.com/Protomothis/smartthings-pc-control/service/status"

// Other systems (a macOS development build of cmd/linux) read nothing.
func newPlatformReader() reader { return nullReader{} }

// nullReader knows no counter: every figure nil.
type nullReader struct{}

func (nullReader) read() status.Telemetry { return status.Telemetry{} }
func (nullReader) close()                 {}
