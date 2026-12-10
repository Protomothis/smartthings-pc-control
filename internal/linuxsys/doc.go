// Package linuxsys is the Linux system layer of the headless client
// (docs/design/linux-agent.md §4): machine identity, host information,
// power through systemd/logind, Wake-on-LAN readiness and sd_notify.
//
// The parsers and algorithms live in files without a build tag so they are
// tested on every OS; the parts that read /etc, /proc and /sys or start
// system tools are in *_linux.go files. External tools are started by
// absolute path with an argument vector, never through a shell.
package linuxsys
