package main

// `smartthings-pc-control setup`: the first configuration of a headless
// server (linux-agent.md §4.4) — the secret, WebUI remote access and the
// Telegram bot — interactive, or from flags for scripts.

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// setupOptions are the flags of `setup`; a nil pointer is a flag not given.
type setupOptions struct {
	Secret          *string
	GenerateSecret  bool
	RemoteWebUI     *bool
	TelegramToken   *string
	TelegramChatID  *string
	TelegramControl *bool
	Port            *int
	// Telemetry is --telemetry on|off (#188): CPU/GPU usage and power in
	// the status.
	Telemetry *bool
}

// any reports whether any flag was given: then setup applies just those
// and asks nothing.
func (o setupOptions) any() bool {
	return o.Secret != nil || o.GenerateSecret || o.RemoteWebUI != nil || o.TelegramToken != nil ||
		o.TelegramChatID != nil || o.TelegramControl != nil || o.Port != nil || o.Telemetry != nil
}

// parseSetupFlags reads the `setup` arguments.
func parseSetupFlags(args []string, stderr io.Writer, steps ...SetupStep) (setupOptions, error) {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	// The add-ons' flags (#186: --proxmox, --proxmox-power).
	for _, st := range steps {
		st.SetupFlags(fs)
	}
	fs.SetOutput(stderr)
	var (
		o       setupOptions
		secret  = fs.String("secret", "", "set the secret the SmartThings driver and the WebUI use")
		remote  = fs.Bool("remote-webui", false, "open the browser WebUI to the LAN (=false closes it)")
		token   = fs.String("telegram-token", "", "Telegram bot token (- clears it)")
		chatID  = fs.String("telegram-chat-id", "", "Telegram chat id notifications go to")
		control = fs.Bool("telegram-control", false, "accept commands from Telegram (=false turns it off)")
		port    = fs.Int("port", 0, "hub API port (the WebUI uses the next one)")
		tel     = fs.String("telemetry", "", "on or off: send CPU/memory/GPU usage and power to SmartThings")
	)
	fs.BoolVar(&o.GenerateSecret, "generate-secret", false, "set a new random secret and print it")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: smartthings-pc-control setup [flags]   (no flags: asks interactively)")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("setup: unexpected argument %q", fs.Arg(0))
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "secret":
			o.Secret = secret
		case "remote-webui":
			o.RemoteWebUI = remote
		case "telegram-token":
			o.TelegramToken = token
		case "telegram-chat-id":
			o.TelegramChatID = chatID
		case "telegram-control":
			o.TelegramControl = control
		case "telemetry":
			o.Telemetry = new(bool) // the value is checked below
		case "port":
			o.Port = port
		}
	})
	if o.Secret != nil && o.GenerateSecret {
		return o, errors.New("setup: --secret and --generate-secret exclude each other")
	}
	if o.Telemetry != nil {
		on, ok := parseOnOff(*tel)
		if !ok {
			return o, fmt.Errorf("setup: --telemetry takes on or off, not %q", *tel)
		}
		*o.Telemetry = on
	}
	return o, nil
}

// parseOnOff reads "on"/"off" (and the usual yes/no, true/false spellings).
func parseOnOff(s string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "on", "yes", "true", "1":
		return true, true
	case "off", "no", "false", "0":
		return false, true
	}
	return false, false
}

// checkSecret refuses a secret the hub cannot send: it travels in a
// header and, on the legacy path, in the URL.
func checkSecret(s string) error {
	switch {
	case s == "":
		return errors.New("the secret must not be empty")
	case strings.ContainsAny(s, " \t\r\n/?#%"):
		return errors.New("the secret must not contain spaces or / ? # %")
	case len(s) < 8:
		return errors.New("use at least 8 characters for the secret")
	}
	return nil
}

// newSecret is 32 random hex digits.
func newSecret() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails (crypto/rand, Go 1.24+)
	return hex.EncodeToString(b)
}

// applyOptions changes cfg as the flags say. shown is a newly generated
// secret, which setup prints once (the user enters it in SmartThings).
func applyOptions(cfg config.Config, o setupOptions) (out config.Config, shown string, err error) {
	if o.GenerateSecret {
		cfg.Secret = newSecret()
		shown = cfg.Secret
	}
	if o.Secret != nil {
		if err := checkSecret(*o.Secret); err != nil {
			return cfg, "", err
		}
		cfg.Secret = *o.Secret
	}
	if o.Port != nil {
		if msg := config.ValidatePort(*o.Port); msg != "" {
			return cfg, "", fmt.Errorf("port %d: %s", *o.Port, msg)
		}
		if *o.Port >= 65535 {
			return cfg, "", fmt.Errorf("port %d: the WebUI needs the next port too", *o.Port)
		}
		cfg.Port = *o.Port
	}
	if o.RemoteWebUI != nil {
		cfg.WebUIRemote = *o.RemoteWebUI
	}
	if o.Telemetry != nil {
		cfg.Telemetry.Enabled = *o.Telemetry
	}
	if o.TelegramToken != nil {
		switch tok := strings.TrimSpace(*o.TelegramToken); tok {
		case "-":
			cfg.Telegram.BotToken = ""
			cfg.Telegram.Enabled = false
		case "":
			return cfg, "", errors.New("--telegram-token is empty (use - to clear it)")
		default:
			cfg.Telegram.BotToken = tok
		}
	}
	if o.TelegramChatID != nil {
		cfg.Telegram.ChatID = strings.TrimSpace(*o.TelegramChatID)
	}
	if o.TelegramControl != nil {
		cfg.Telegram.ControlEnabled = *o.TelegramControl
	}
	// A token and a chat id are what Telegram needs; having both turns it
	// on, as the WebUI's Telegram tab does after a test message.
	if (o.TelegramToken != nil || o.TelegramChatID != nil) && cfg.Telegram.BotToken != "" && cfg.Telegram.ChatID != "" {
		cfg.Telegram.Enabled = true
	}
	if cfg.WebUIRemote && cfg.Secret == "" {
		return cfg, "", errors.New("WebUI remote access needs a secret (add --secret or --generate-secret)")
	}
	return cfg, shown, nil
}

// prompter asks one question at a time on in/out.
type prompter struct {
	in  *bufio.Reader
	out io.Writer
}

// ask prints question and returns the trimmed answer ("" on Enter or EOF).
func (p prompter) ask(question string) string {
	fmt.Fprint(p.out, question)
	line, _ := p.in.ReadString('\n')
	return strings.TrimSpace(line)
}

// yesNo asks a yes/no question; Enter keeps def.
func (p prompter) yesNo(question string, def bool) bool {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	switch strings.ToLower(p.ask(fmt.Sprintf("%s [%s]: ", question, hint))) {
	case "y", "yes":
		return true
	case "n", "no":
		return false
	}
	return def
}

// interview asks for each setting, showing what is there now, and returns
// the same options the flags would give.
func interview(cfg config.Config, p prompter) setupOptions {
	var o setupOptions
	fmt.Fprintln(p.out, "SmartThings PC Control setup. Enter keeps the current value.")
	fmt.Fprintln(p.out)
	if cfg.Secret == "" {
		fmt.Fprintln(p.out, "1. Secret: not set. The SmartThings driver and the WebUI need it.")
	} else {
		fmt.Fprintln(p.out, "1. Secret: set.")
	}
	for {
		s := p.ask("   New secret (Enter: " + map[bool]string{true: "generate one", false: "keep"}[cfg.Secret == ""] + "): ")
		if s == "" {
			o.GenerateSecret = cfg.Secret == ""
			break
		}
		if err := checkSecret(s); err != nil {
			fmt.Fprintf(p.out, "   %v\n", err)
			continue
		}
		o.Secret = &s
		break
	}
	fmt.Fprintln(p.out)
	remote := p.yesNo("2. Open the browser WebUI to the LAN (port "+fmt.Sprint(cfg.Port+1)+")?", cfg.WebUIRemote)
	o.RemoteWebUI = &remote
	fmt.Fprintln(p.out)
	state := "not set"
	if cfg.Telegram.BotToken != "" {
		state = "set"
	}
	fmt.Fprintf(p.out, "3. Telegram (optional): bot token %s, chat id %q.\n", state, cfg.Telegram.ChatID)
	if tok := p.ask("   Bot token (Enter: keep, -: remove): "); tok != "" {
		o.TelegramToken = &tok
	}
	if cfg.Telegram.BotToken != "" || o.TelegramToken != nil && *o.TelegramToken != "-" {
		if id := p.ask("   Chat id (Enter: keep): "); id != "" {
			o.TelegramChatID = &id
		}
		ctl := p.yesNo("   Accept commands (/shutdown, /restart, …) from Telegram?", cfg.Telegram.ControlEnabled)
		o.TelegramControl = &ctl
	}
	fmt.Fprintln(p.out)
	tel := p.yesNo("4. Send CPU/memory/GPU usage and power to SmartThings (runs nvidia-smi every 5 s if present)?", cfg.Telemetry.Enabled)
	o.Telemetry = &tel
	return o
}

// runSetup is `setup`: load config.json from dir, apply the flags or the
// interview, save it 0600 with the folder's owner, and say what is next.
func runSetup(args []string, dir string, stdin io.Reader, stdout, stderr io.Writer, exts ...Extension) int {
	var steps []SetupStep
	for _, x := range exts {
		if st, ok := x.(SetupStep); ok {
			steps = append(steps, st)
		}
	}
	o, err := parseSetupFlags(args, stderr, steps...)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	cfg := config.Load(dir)
	p := prompter{in: bufio.NewReader(stdinOrEmpty(stdin)), out: stdout}
	interactive := !o.any()
	for _, st := range steps {
		if st.SetupGiven() {
			interactive = false
		}
	}
	if interactive {
		o = interview(cfg, p)
		fmt.Fprintln(stdout)
	}
	cfg, shown, err := applyOptions(cfg, o)
	if err != nil {
		fmt.Fprintln(stderr, "setup:", err)
		return 2
	}
	if err := writeConfig(dir, cfg); err != nil {
		fmt.Fprintln(stderr, "setup:", err)
		if errors.Is(err, os.ErrPermission) && !isRoot() {
			fmt.Fprintln(stderr, "run it as root: sudo smartthings-pc-control setup")
		}
		return 1
	}
	fmt.Fprintf(stdout, "Saved %s\n", filepath.Join(dir, config.FileName))
	if shown != "" {
		fmt.Fprintf(stdout, "\nSecret: %s\nEnter it in the SmartThings app (device settings). It is not shown again.\n", shown)
	}
	// The add-ons' step after config.json, which they may need (#186).
	var next []string
	for _, st := range steps {
		if interactive || st.SetupGiven() {
			if err := st.SetupRun(interactive, p.yesNo, stdout, stderr); err != nil {
				fmt.Fprintln(stderr, "setup:", err)
				return 1
			}
		}
		next = append(next, st.NextLines()...)
	}
	printNext(stdout, cfg, next...)
	return 0
}

// writeConfig saves cfg to dir/config.json: the folder 0700 if it has to
// be made, the file 0600 (config.Save), owned like its folder.
func writeConfig(dir string, cfg config.Config) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if _, err := config.Save(dir, cfg); err != nil {
		return err
	}
	return keepDirOwner(dir, filepath.Join(dir, config.FileName))
}

// printNext is what to do after setup, the add-ons' lines (extra) last.
func printNext(w io.Writer, cfg config.Config, extra ...string) {
	fmt.Fprintln(w, "\nNext:")
	fmt.Fprintln(w, "  sudo systemctl restart smartthings-pc-control   # apply the settings")
	fmt.Fprintln(w, "  SmartThings app: Add device > Scan nearby, then enter the secret in the device settings")
	fmt.Fprintf(w, "  Allow TCP %d and UDP 1900 (discovery) in the firewall if one is on\n", cfg.Port)
	if cfg.Secret != "" {
		fmt.Fprintf(w, "  WebUI: %s on this machine, or SmartThings PC Control in the app menu (sign in with the secret)\n", localWebUIURL(cfg.Port+1))
	}
	if cfg.WebUIRemote {
		fmt.Fprintf(w, "  WebUI from the LAN: http://<this host>:%d (also allow TCP %d)\n", cfg.Port+1, cfg.Port+1)
	}
	fmt.Fprintln(w, "  smartthings-pc-control status                  # check it answers")
	for _, line := range extra {
		fmt.Fprintln(w, "  "+line)
	}
}
