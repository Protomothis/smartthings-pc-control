package linuxsys

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"testing"
)

// fakeRunner records argv and answers with out/err.
type fakeRunner struct {
	argv [][]string
	out  []byte
	err  error
}

func (f *fakeRunner) run(_ context.Context, argv ...string) ([]byte, error) {
	f.argv = append(f.argv, argv)
	return f.out, f.err
}

func TestPowerActionsRunSystemctl(t *testing.T) {
	ctx := context.Background()
	for verb, act := range map[string]func(*Power) error{
		"poweroff":  func(p *Power) error { return p.PowerOff(ctx) },
		"reboot":    func(p *Power) error { return p.Reboot(ctx) },
		"suspend":   func(p *Power) error { return p.Suspend(ctx) },
		"hibernate": func(p *Power) error { return p.Hibernate(ctx) },
	} {
		f := &fakeRunner{}
		if err := act(&Power{Run: f.run}); err != nil {
			t.Fatalf("%s: %v", verb, err)
		}
		want := [][]string{{"systemctl", "--no-ask-password", verb}}
		if !reflect.DeepEqual(f.argv, want) {
			t.Errorf("%s argv = %q, want %q", verb, f.argv, want)
		}
	}

	f := &fakeRunner{err: errors.New("exit status 1: Access denied")}
	if err := (&Power{Run: f.run}).PowerOff(ctx); err == nil {
		t.Fatal("failed systemctl reported success")
	}
}

func TestCanAsksLogind(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		reply string
		err   error
		want  bool
		fails bool
	}{
		{reply: "s \"yes\"\n", want: true},
		{reply: "s \"no\"\n"},
		{reply: "s \"na\"\n"},
		{reply: "s \"challenge\"\n"},
		{reply: "b true\n", fails: true},
		{err: exec.ErrNotFound, fails: true},
	} {
		f := &fakeRunner{out: []byte(tc.reply), err: tc.err}
		got, err := (&Power{Run: f.run}).CanSuspend(ctx)
		if got != tc.want || (err != nil) != tc.fails {
			t.Errorf("reply %q err %v: got %v, %v", tc.reply, tc.err, got, err)
		}
		want := []string{"busctl", "call", "--system", "org.freedesktop.login1", "/org/freedesktop/login1", "org.freedesktop.login1.Manager", "CanSuspend"}
		if len(f.argv) != 1 || !reflect.DeepEqual(f.argv[0], want) {
			t.Errorf("argv = %q", f.argv)
		}
	}

	f := &fakeRunner{out: []byte(`s "yes"`)}
	p := &Power{Run: f.run}
	p.CanPowerOff(ctx)
	p.CanHibernate(ctx)
	if f.argv[0][6] != "CanPowerOff" || f.argv[1][6] != "CanHibernate" {
		t.Errorf("methods = %q", f.argv)
	}
}

func TestParseBusctlString(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{`s "yes"`, "yes", true},
		{"  s \"na\"\n", "na", true},
		{`s ""`, "", true},
		{`s yes`, "", false},
		{`as 1 "yes"`, "", false},
		{"", "", false},
	} {
		got, err := ParseBusctlString([]byte(tc.in))
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("ParseBusctlString(%q) = %q, %v", tc.in, got, err)
		}
	}
}

func TestToolPathNeverUsesPATH(t *testing.T) {
	have := map[string]bool{"/sbin/ethtool": true, "/usr/bin/systemctl": true}
	exists := func(p string) bool { return have[p] }
	for name, want := range map[string]string{"ethtool": "/sbin/ethtool", "systemctl": "/usr/bin/systemctl"} {
		if got, err := toolPath(name, exists); err != nil || got != want {
			t.Errorf("toolPath(%s) = %q, %v", name, got, err)
		}
	}
	if _, err := toolPath("busctl", exists); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("missing busctl: %v", err)
	}
	if _, err := toolPath("sh", exists); err == nil {
		t.Error("unknown tool allowed")
	}
}
