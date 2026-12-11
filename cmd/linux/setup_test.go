package main

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/secret"
)

func TestApplyOptions(t *testing.T) {
	str := func(s string) *string { return &s }
	yes, no := true, false
	base := config.Default().WithDefaults()

	cases := []struct {
		name    string
		in      config.Config
		o       setupOptions
		wantErr string
		check   func(config.Config, string) bool
	}{
		{"secret", base, setupOptions{Secret: str("hunter2hunter2")}, "",
			func(c config.Config, shown string) bool { return c.Secret == "hunter2hunter2" && shown == "" }},
		{"generated secret is shown once", base, setupOptions{GenerateSecret: true}, "",
			func(c config.Config, shown string) bool { return len(c.Secret) == 32 && shown == c.Secret }},
		{"short secret", base, setupOptions{Secret: str("abc")}, "at least 8", nil},
		{"slash in secret", base, setupOptions{Secret: str("abc/defghij")}, "must not contain", nil},
		{"remote WebUI needs a secret", base, setupOptions{RemoteWebUI: &yes}, "needs a secret", nil},
		{"remote WebUI with secret", base, setupOptions{GenerateSecret: true, RemoteWebUI: &yes}, "",
			func(c config.Config, _ string) bool { return c.WebUIRemote }},
		{"telegram token and chat enable it", base, setupOptions{TelegramToken: str("123:abc"), TelegramChatID: str("42"), TelegramControl: &yes}, "",
			func(c config.Config, _ string) bool {
				return c.Telegram.Enabled && c.Telegram.BotToken == "123:abc" && c.Telegram.ChatID == "42" && c.Telegram.ControlEnabled
			}},
		{"token alone does not enable it", base, setupOptions{TelegramToken: str("123:abc")}, "",
			func(c config.Config, _ string) bool { return !c.Telegram.Enabled }},
		{"- clears the token", func() config.Config {
			c := base
			c.Telegram = config.TelegramConfig{Enabled: true, BotToken: "1:x", ChatID: "42"}
			return c
		}(), setupOptions{TelegramToken: str("-"), TelegramControl: &no}, "",
			func(c config.Config, _ string) bool { return !c.Telegram.Enabled && c.Telegram.BotToken == "" }},
		{"port 65535 leaves no WebUI port", base, setupOptions{Port: func() *int { p := 65535; return &p }()}, "next port", nil},
	}
	for _, c := range cases {
		got, shown, err := applyOptions(c.in, c.o)
		switch {
		case c.wantErr != "":
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: err = %v, want %q", c.name, err, c.wantErr)
			}
		case err != nil:
			t.Errorf("%s: %v", c.name, err)
		case !c.check(got, shown):
			t.Errorf("%s: config %+v shown %q", c.name, got, shown)
		}
	}
}

// Flags write config.json without asking anything; status then shows the
// settings but never the secret or the token.
func TestSetupFlagsAndStatusHideSecrets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "etc")
	var out, errb bytes.Buffer
	// A port nobody listens on: the machine running the tests may have the
	// real (Windows) service on 5001.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	free := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	args := []string{"--secret", "topsecret123", "--remote-webui", "--telegram-token", "777:bottoken", "--telegram-chat-id", "42", "--port", free}
	if code := runSetup(args, dir, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("setup = %d: %s", code, errb.String())
	}
	if strings.Contains(out.String(), "topsecret123") {
		t.Error("setup echoed a secret the user typed")
	}
	cfg := config.Load(dir)
	if tok, _ := secret.Unprotect(cfg.Telegram.BotToken); cfg.Secret != "topsecret123" || !cfg.WebUIRemote || !cfg.Telegram.Enabled || tok != "777:bottoken" {
		t.Fatalf("saved %+v", cfg)
	}
	if _, err := os.Stat(filepath.Join(dir, config.FileName)); err != nil {
		t.Fatal(err)
	}

	var st bytes.Buffer
	plat := newFakePlatform()
	runStatus(dir, plat, &st)
	for _, s := range []string{"topsecret123", "777:bottoken"} {
		if strings.Contains(st.String(), s) {
			t.Errorf("status printed a secret:\n%s", st.String())
		}
	}
	if !strings.Contains(st.String(), "secret set") || !strings.Contains(st.String(), "not answering") {
		t.Errorf("status:\n%s", st.String())
	}

	if code := runSetup([]string{"--secret", "x y"}, dir, nil, &out, &errb); code != 2 {
		t.Errorf("bad secret: exit %d", code)
	}
}

// The interview: Enter on an empty secret generates one, which is printed
// once; the answers are saved.
func TestSetupInterview(t *testing.T) {
	dir := t.TempDir()
	in := strings.NewReader("\ny\n123:tok\n42\nn\n")
	var out, errb bytes.Buffer
	if code := runSetup(nil, dir, in, &out, &errb); code != 0 {
		t.Fatalf("setup = %d: %s", code, errb.String())
	}
	cfg := config.Load(dir)
	if len(cfg.Secret) != 32 || !cfg.WebUIRemote || cfg.Telegram.ChatID != "42" || !cfg.Telegram.Enabled || cfg.Telegram.ControlEnabled {
		t.Fatalf("saved %+v", cfg)
	}
	if strings.Count(out.String(), cfg.Secret) != 1 {
		t.Errorf("the generated secret must be shown exactly once:\n%s", out.String())
	}
}

// --telemetry on|off writes telemetry.enabled (#188); anything else is
// refused before config.json is touched.
func TestSetupTelemetryFlag(t *testing.T) {
	for _, c := range []struct {
		arg  string
		want bool
		ok   bool
	}{{"on", true, true}, {"off", false, true}, {"YES", true, true}, {"maybe", false, false}} {
		var errb bytes.Buffer
		o, err := parseSetupFlags([]string{"--telemetry", c.arg}, &errb)
		if !c.ok {
			if err == nil {
				t.Errorf("%s: accepted", c.arg)
			}
			continue
		}
		if err != nil || o.Telemetry == nil || !o.any() {
			t.Fatalf("%s: %+v %v", c.arg, o, err)
		}
		cfg := config.Default().WithDefaults()
		cfg.Telemetry.Enabled = !c.want
		got, _, err := applyOptions(cfg, o)
		if err != nil || got.Telemetry.Enabled != c.want {
			t.Errorf("%s: telemetry %v, err %v", c.arg, got.Telemetry.Enabled, err)
		}
	}
}
