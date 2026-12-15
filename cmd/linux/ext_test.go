package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/core"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
	"github.com/Protomothis/smartthings-pc-control/service/tgcontrol"
	"github.com/Protomothis/smartthings-pc-control/service/webui"
)

// fakeAddon implements every optional interface of ext.go.
type fakeAddon struct {
	emit     func(string, string, map[string]string)
	changed  func()
	flagOn   *bool
	ran      []string
	cliArgs  []string
	cliInput string
}

func (*fakeAddon) Name() string                      { return "fake" }
func (*fakeAddon) Commands() map[string]core.Command { return nil }
func (*fakeAddon) Start(<-chan struct{})             {}
func (f *fakeAddon) Attach(emit func(string, string, map[string]string), _ func() string, changed func()) {
	f.emit, f.changed = emit, changed
}
func (*fakeAddon) StatusBlock() (any, bool) { return map[string]int{"running": 1, "total": 2}, true }
func (*fakeAddon) TelegramCommands() []tgcontrol.ExtCommand {
	return []tgcontrol.ExtCommand{{Name: "guests", Handle: func(context.Context, string, []string) (string, *telegram.InlineKeyboard) {
		return "two guests", nil
	}}}
}
func (*fakeAddon) TelegramStatus(string) []string { return []string{"guests: 1/2"} }
func (*fakeAddon) WebUI() webui.Extension         { return nil }
func (*fakeAddon) EventNote(ev notify.Event, lang string) string {
	if ev.Key() == "power.stopping" {
		return "note " + lang
	}
	return ""
}
func (f *fakeAddon) SetupFlags(fs *flag.FlagSet) {
	f.flagOn = fs.Bool("fake", false, "turn the fake on")
}
func (f *fakeAddon) SetupGiven() bool { return f.flagOn != nil && *f.flagOn }
func (f *fakeAddon) SetupRun(interactive bool, yesNo func(string, bool) bool, stdout, _ io.Writer) error {
	if interactive {
		f.ran = append(f.ran, fmt.Sprint("asked ", yesNo("Fake?", true)))
		return nil
	}
	f.ran = append(f.ran, "flag")
	return nil
}
func (*fakeAddon) NextLines() []string { return []string{"fake: next line"} }
func (*fakeAddon) CLIName() string     { return "fake" }
func (*fakeAddon) CLIUsage() string    { return "fake      the fake add-on" }
func (f *fakeAddon) RunCLI(args []string, stdin *bufio.Reader, stdout, _ io.Writer) int {
	f.cliArgs = args
	f.cliInput, _ = stdin.ReadString('\n')
	fmt.Fprintln(stdout, "fake ran")
	return 3
}
func (*fakeAddon) CLIStatus() []string { return []string{"Fake:      on"} }

// An add-on's status block, bot command and /status line, and note reach
// the surfaces; with none the status has no "extensions" key.
func TestExtensionHooks(t *testing.T) {
	plain := newTestAgent(t, newFakePlatform(), config.Config{})
	b, _ := json.Marshal(plain.st.BuildStatus(plain.config()))
	if strings.Contains(string(b), `"extensions"`) {
		t.Errorf("status without an add-on has extensions: %s", b)
	}

	f := &fakeAddon{}
	plat := newFakePlatform()
	cfg := config.Config{Secret: testSecret}
	a := newAgent(plat, "v1.3.0-test", paths{Config: t.TempDir(), State: t.TempDir()}, cfg.WithDefaults(), f)
	t.Cleanup(func() { a.awake.Shutdown() })
	b, _ = json.Marshal(a.st.BuildStatus(a.config()))
	if !strings.Contains(string(b), `"extensions":{"fake":{"running":1,"total":2}}`) {
		t.Errorf("status: %s", b)
	}
	if f.emit == nil || f.changed == nil {
		t.Fatal("Attach was not called")
	}
	f.changed() // the bot reconciles; not running, nothing happens

	h, _, _ := a.tg.HandleCommand(context.Background(), "1", "guests", nil)
	if !strings.Contains(h, "two guests") {
		t.Errorf("/guests = %q", h)
	}
	h, _, _ = a.tg.HandleCommand(context.Background(), "1", "status", nil)
	if !strings.Contains(h, "guests: 1/2") {
		t.Errorf("/status = %q", h)
	}
	if n := extNote([]Extension{f, f}); n(notify.Event{Category: "power", Kind: "stopping"}, "en") != "note en\nnote en" {
		t.Error("notes are not joined one per line")
	}
	if extNote(nil) != nil {
		t.Error("a note without add-ons")
	}
}

// setup asks the add-on in the interview, or runs only its flag; status,
// the usage text and the subcommand carry its lines.
func TestExtensionSetupAndCLI(t *testing.T) {
	f := &fakeAddon{}
	var out, errb bytes.Buffer
	in := strings.NewReader("\nn\n\nn\ny\n")
	if code := runSetup(nil, t.TempDir(), in, &out, &errb, f); code != 0 {
		t.Fatalf("setup = %d: %s", code, errb.String())
	}
	if len(f.ran) != 1 || f.ran[0] != "asked true" || !strings.Contains(out.String(), "fake: next line") {
		t.Errorf("interview ran %v:\n%s", f.ran, out.String())
	}

	f = &fakeAddon{}
	out.Reset()
	if code := runSetup([]string{"--fake"}, t.TempDir(), nil, &out, &errb, f); code != 0 {
		t.Fatalf("setup --fake = %d: %s", code, errb.String())
	}
	if len(f.ran) != 1 || f.ran[0] != "flag" || strings.Contains(out.String(), "New secret") {
		t.Errorf("flag run %v:\n%s", f.ran, out.String())
	}

	out.Reset()
	if code := dispatch([]string{"fake", "status", "-x"}, strings.NewReader("line\n"), &out, &errb, f); code != 3 {
		t.Errorf("dispatch fake = %d", code)
	}
	if strings.Join(f.cliArgs, " ") != "status -x" || f.cliInput != "line\n" || out.String() != "fake ran\n" {
		t.Errorf("cli args %v input %q out %q", f.cliArgs, f.cliInput, out.String())
	}
	out.Reset()
	dispatch([]string{"help"}, nil, &out, &errb, f)
	if !strings.Contains(out.String(), "fake      the fake add-on") {
		t.Errorf("usage:\n%s", out.String())
	}
	out.Reset()
	runStatus(t.TempDir(), newFakePlatform(), &out, f)
	if !strings.Contains(out.String(), "Fake:      on") {
		t.Errorf("status:\n%s", out.String())
	}
}
