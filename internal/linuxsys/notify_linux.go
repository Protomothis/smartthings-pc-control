package linuxsys

import (
	"net"
	"os"
)

// NotifyReady tells systemd the service finished starting (Type=notify).
func NotifyReady() error { return notify("READY=1") }

// NotifyStopping tells systemd the service is shutting down.
func NotifyStopping() error { return notify("STOPPING=1") }

// NotifyStatus sets the one-line status `systemctl status` shows.
func NotifyStatus(s string) error { return notify(statusMessage(s)) }

// notify sends one datagram to $NOTIFY_SOCKET; it does nothing when the
// variable is unset (not started by systemd, or not Type=notify).
func notify(msg string) error {
	target, err := notifyTarget(os.Getenv("NOTIFY_SOCKET"))
	if err != nil || target == "" {
		return err
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: target, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte(msg))
	return err
}
