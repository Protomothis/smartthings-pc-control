package linuxsys

import "testing"

func TestNotifyTarget(t *testing.T) {
	for _, tc := range []struct {
		env, want string
		ok        bool
	}{
		{"", "", true},
		{"/run/systemd/notify", "/run/systemd/notify", true},
		{"@/org/freedesktop/systemd1/notify/123", "@/org/freedesktop/systemd1/notify/123", true},
		{"@", "", false},
		{"vsock:2:1234", "", false},
		{"relative/sock", "", false},
	} {
		got, err := notifyTarget(tc.env)
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("notifyTarget(%q) = %q, %v", tc.env, got, err)
		}
	}
}

func TestStatusMessageIsOneLine(t *testing.T) {
	if got := statusMessage("hub connected\nREADY=1\r\n  ok"); got != "STATUS=hub connected READY=1 ok" {
		t.Fatalf("statusMessage = %q", got)
	}
}
