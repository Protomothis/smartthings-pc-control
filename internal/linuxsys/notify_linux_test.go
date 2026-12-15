package linuxsys

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNotifySendsDatagram(t *testing.T) {
	for _, name := range []string{
		filepath.Join(t.TempDir(), "notify"),
		fmt.Sprintf("@stpc-test-%d", os.Getpid()), // abstract
	} {
		l, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: name, Net: "unixgram"})
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("NOTIFY_SOCKET", name)
		if err := NotifyReady(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		l.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 64)
		n, err := l.Read(buf)
		l.Close()
		if err != nil || string(buf[:n]) != "READY=1" {
			t.Fatalf("%s: got %q, %v", name, buf[:n], err)
		}
	}

	t.Setenv("NOTIFY_SOCKET", "")
	if err := NotifyStopping(); err != nil {
		t.Fatalf("unset: %v", err)
	}
}
