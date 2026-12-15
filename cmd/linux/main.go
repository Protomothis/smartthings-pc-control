// Command smartthings-pc-control is the headless Linux client of
// SmartThings PC Control (#185, docs/design/linux-agent.md): a systemd
// service that lets the SmartThings Edge driver, Telegram and a browser
// WebUI power a server off, restart it, put it to sleep and see its
// Wake-on-LAN state.
//
//	smartthings-pc-control run      the daemon (systemd ExecStart)
//	smartthings-pc-control setup    secret, WebUI remote access, Telegram
//	smartthings-pc-control status   daemon, configuration, Wake-on-LAN
//	smartthings-pc-control open     the local WebUI in the browser (app menu)
//	smartthings-pc-control update   check for, verify and install a new release
//	smartthings-pc-control version
//
// Built as `go build -ldflags "-X main.Version=<v>" ./cmd/linux` with
// CGO_ENABLED=0. The package builds on every OS so its logic is tested on
// the Windows development machine; the system calls are Linux only
// (platform_linux.go).
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
)

// Version is set at build time (-X main.Version=v1.3.0).
var Version = "dev"

// telegramBaseURL is where the Bot API clients point.
var telegramBaseURL = telegram.DefaultBaseURL

const usage = `usage: smartthings-pc-control <command>

commands:
  run       run the service (systemd starts it)
  setup     set the secret, WebUI remote access and Telegram (sudo)
  status    show whether the service answers, the settings and Wake-on-LAN
  open      open the WebUI on this machine in the browser (the app menu entry)
  update    install the newest release, signature-checked (sudo; --check,
            --pre/--stable for this run, --version vX.Y.Z, --force);
            update --channel pre|stable saves the channel (sudo), then checks
  version   print the version
`

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, extensions()...))
}

// extensions are the optional add-ons (linux-agent.md §7). This is the one
// place that names them: nothing else in the client imports ext/.
func extensions() []Extension {
	return []Extension{proxmox.New(proxmox.Options{ConfigDir: defaultPaths.Config, KeepOwner: keepDirOwner})}
}

// dispatch runs one subcommand and returns the exit code.
func dispatch(args []string, stdin io.Reader, stdout, stderr io.Writer, exts ...Extension) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageWith(exts))
		return 2
	}
	switch args[0] {
	case "run":
		if runtime.GOOS != "linux" {
			fmt.Fprintln(stderr, "the Linux client runs on Linux only")
			return 1
		}
		logx.InitWriter(os.Stderr) // journald stamps and keeps it
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return newDaemon(newPlatform(), Version, defaultPaths, exts...).run(ctx)
	case "setup":
		return runSetup(args[1:], defaultPaths.Config, stdin, stdout, stderr, exts...)
	case "status":
		return runStatus(defaultPaths.Config, newPlatform(), stdout, exts...)
	case "open":
		return runOpen(defaultPaths, openBrowser, stdout, stderr)
	case "update":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runUpdate(ctx, newUpdater(Version, stdout, stderr), args[1:])
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "smartthings-pc-control %s (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
		return 0
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usageWith(exts))
		return 0
	}
	if c := extCLI(exts, args[0]); c != nil {
		return c.RunCLI(args[1:], bufio.NewReader(stdinOrEmpty(stdin)), stdout, stderr)
	}
	fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usageWith(exts))
	return 2
}

// usageWith is the usage text with the add-ons' subcommands.
func usageWith(exts []Extension) string {
	out := usage
	for _, x := range exts {
		if c, ok := x.(CLICommand); ok {
			out += "  " + c.CLIUsage() + "\n"
		}
	}
	return out
}

// stdinOrEmpty is r, or an empty reader for nil (the tests).
func stdinOrEmpty(r io.Reader) io.Reader {
	if r == nil {
		return strings.NewReader("")
	}
	return r
}
