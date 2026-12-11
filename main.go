package main

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"github.com/Protomothis/smartthings-pc-control/gui"
	"github.com/Protomothis/smartthings-pc-control/service"
	"github.com/Protomothis/smartthings-pc-control/ui"
	"github.com/Protomothis/smartthings-pc-control/useraction"
)

var Version = "dev"

// attachParentConsole reconnects stdout/stderr to the launching terminal.
// The binary is built with -H=windowsgui so no console window pops up on
// double-click or "gui"; without this, CLI commands would print nothing.
func attachParentConsole() {
	const attachParentProcess = ^uintptr(0) // (DWORD)-1
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	if ret, _, _ := proc.Call(attachParentProcess); ret == 0 {
		return // no parent console (double-click, service) — nothing to do
	}
	// Only rebind handles that are missing — when the shell pipes or
	// redirects output, the inherited handles must stay untouched.
	if os.Stdout.Fd() == 0 || int(os.Stdout.Fd()) == -1 {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout = f
		}
	}
	if os.Stderr.Fd() == 0 || int(os.Stderr.Fd()) == -1 {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stderr = f
		}
	}
}

func main() {
	attachParentConsole()
	service.Version = Version

	if len(os.Args) < 2 {
		// No arguments: Windows service context → run the service;
		// interactive (double-click) → open the native GUI with tray.
		if isSvc, _ := svc.IsWindowsService(); isSvc {
			service.RunService()
		} else {
			ui.Run(Version, false)
		}
		return
	}

	cmd := strings.ToLower(os.Args[1])
	switch cmd {
	case "install":
		if err := service.Install(); err != nil {
			fmt.Fprintf(os.Stderr, "Install failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Service installed and started successfully.")
		fmt.Println("  - Listening on port 5001")
		fmt.Println("  - Firewall rule added")
		fmt.Println("  - Service set to auto-start on boot")
		fmt.Println("  - Manage via the desktop app (double-click the exe)")
		fmt.Println("  - Browser WebUI is disabled by default; enable it in app settings")
		// Show completion dialog if launched from GUI installer
		if len(os.Args) > 2 && os.Args[2] == "--gui" {
			service.ShowInstallCompleteDialog()
		}

	case "uninstall":
		if err := service.Uninstall(); err != nil {
			fmt.Fprintf(os.Stderr, "Uninstall failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Service uninstalled successfully.")

	case "status":
		service.Status()

	case "version":
		fmt.Printf("SmartThings PC Control %s\n", Version)

	case "run":
		// Run in console mode (for debugging)
		service.RunConsole()

	case "gui":
		// The desktop app (package ui, Gio): tray icon and window, talking to
		// the running service via its localhost API. "--minimized" (login
		// autostart, the service waking the tray) keeps the window hidden,
		// tray only. The double-click (no arguments), the Start menu
		// shortcut, the autostart Run key, the service's tray launch and the
		// self-updater's relaunch all come through here.
		minimized := len(os.Args) > 2 && os.Args[2] == "--minimized"
		ui.Run(Version, minimized)

	case "toast":
		// Invoked by toast notification action buttons (stpc:// protocol).
		// The update toast's [지금 업데이트] goes to the app (its update
		// page and question), the grace toast's buttons to the service.
		if len(os.Args) > 2 {
			if gui.IsUpdateToastAction(os.Args[2]) {
				ui.RunUpdateRequest(Version)
			} else {
				gui.HandleToastAction(os.Args[2])
			}
		}

	case "user-action":
		// Hidden: runs one user-session action in this process and prints
		// its one JSON line, exit 0/1; see useraction/useraction.go. The
		// service no longer launches it (#164: the tray app runs the same
		// code in-process, package trayexec); it stays for checking an
		// action by hand from a terminal. In debug mode a crash is
		// recorded (#133); os.Exit skips defers, hence the order.
		stopCrashDump := useraction.StartCrashDump(Version)
		code := useraction.Main(os.Args[2:], os.Stdout)
		stopCrashDump()
		os.Exit(code)

	case "update-apply":
		// Hidden: launched elevated by the GUI's self-updater as
		// `update-apply "<newExe>" <guiPid> "<update.json>" "<update.json.sig>"`.
		// Re-verifies the staged files, swaps the installed exe and
		// relaunches the GUI; see gui/selfupdate.go.
		args, err := gui.ParseUpdateApplyArgs(os.Args[2:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			gui.AbortUpdateApply(err)
			os.Exit(2)
		}
		if err := gui.ApplyUpdate(args, Version); err != nil {
			fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
			os.Exit(1)
		}

	case "update-install":
		// Hidden (#166): launched elevated by the tray of a copy the setup
		// program installed, as `update-install "<setup.exe>" <guiPid>
		// "<update.json>" "<update.json.sig>"`. Re-verifies the staged
		// setup and runs it silently; see gui/installerupdate.go.
		args, err := gui.ParseUpdateApplyArgs(os.Args[2:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			gui.AbortUpdateApply(err)
			os.Exit(2)
		}
		if err := gui.InstallUpdate(args, Version); err != nil {
			fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
			os.Exit(1)
		}

	case "relaunch-gui":
		// Hidden (#166): the elevated setup program starts the tray this
		// way, so it runs as the desktop user rather than elevated.
		gui.RelaunchTray()

	default:
		fmt.Printf("SmartThings PC Control %s\n", Version)
		fmt.Println("")
		fmt.Println("Usage:")
		fmt.Println("  install     Install and start the service")
		fmt.Println("  uninstall   Stop and remove the service")
		fmt.Println("  status      Show service status")
		fmt.Println("  version     Show version")
		fmt.Println("  run         Run in console mode (debug)")
		fmt.Println("  gui [--minimized]  Open the desktop app (tray only with --minimized)")
		fmt.Println("")
		fmt.Println("No arguments = run as Windows service")
	}
}
