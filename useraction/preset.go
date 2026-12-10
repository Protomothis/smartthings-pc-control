package useraction

// Preset execution (#109, docs/design/media-notify.md §10). The service only
// ever sends a slot number from the network; the type, path and arguments
// come from config.json and reach this child as a fixed argument vector.
//
//	program  CreateProcess(path, argv) — no shell, working directory = the exe's folder
//	url      ShellExecute("open", url) — http/https only (the parser checks)
//	script   .ps1 → powershell.exe -NoProfile -ExecutionPolicy Bypass -File <path> args…
//	         .bat/.cmd → cmd.exe /d /v:off /s /c ""<path>" "arg"…"
//
// Interpreters are started by absolute path under the Windows directory
// (internal/systool). Every argument is quoted with syscall.EscapeArg (the
// MSVCRT rules CommandLineToArgvW and PowerShell follow); cmd.exe has rules
// of its own, so for batch files every argument is double-quoted and the
// characters quoting cannot neutralise there (" and %) are refused. The
// launched program is not waited for.

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// programExts are what a "program" preset may start. A .bat or .cmd given
// to CreateProcess runs through cmd.exe with its own parsing, so batch
// files must use the "script" type and its explicit quoting.
var programExts = map[string]bool{".exe": true, ".com": true}

// cmdUnsafe are the characters cmd.exe acts on even inside double quotes.
const cmdUnsafe = `"%`

// ValidatePresetLaunch checks what the parser leaves to the preset rules:
// program and script paths must be absolute, a program must be an .exe or
// .com, and a batch file's path and arguments must be free of " and %.
// The service applies it to config.json too, so an entry that could never
// run is rejected when it is saved rather than when it is used.
func ValidatePresetLaunch(typ, path string, args []string) error {
	switch typ {
	case "program", "script":
		if !isAbsWindowsPath(path) {
			return badArgs("preset: %s path must be absolute (C:\\… or \\\\server\\…)", typ)
		}
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case typ == "program" && !programExts[ext]:
		return badArgs("preset: a program must be an .exe (use the script type for .bat, .cmd and .ps1)")
	case typ == "script" && (ext == ".bat" || ext == ".cmd"):
		if strings.ContainsAny(path, cmdUnsafe) {
			return badArgs(`preset: a batch file path must not contain " or %%`)
		}
		for _, a := range args {
			if strings.ContainsAny(a, cmdUnsafe) {
				return badArgs(`preset: batch file arguments must not contain " or %%`)
			}
		}
	}
	return nil
}

// isAbsWindowsPath accepts "C:\dir\x.exe" and "\\server\share\x.exe" —
// filepath.IsAbs on Windows, spelled out so the rule does not depend on the
// build's GOOS.
func isAbsWindowsPath(p string) bool {
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		c := p[0] | 0x20
		return c >= 'a' && c <= 'z'
	}
	return strings.HasPrefix(p, `\\`) && len(p) > 2 && p[2] != '\\' && p[2] != '?' && p[2] != '.'
}

// Reasons of a failed preset start (Error.Reason). The message names the
// file by its base name only; the full error is in Detail, for
// service.log.
const (
	PresetNotFound     = "not_found"     // the program or script file is missing
	PresetAccessDenied = "access_denied" // Windows refused to open or start it
	PresetStartFailed  = "start_failed"  // any other start failure
	PresetURLFailed    = "url_failed"    // Windows could not open the URL or app link (no browser, no app for the protocol)
)

// PresetFileName is the base name of a preset path ("run.ps1" for
// C:\Users\kim\scripts\run.ps1): what a message may say about the file
// without giving away the folder layout.
func PresetFileName(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// presetStartError words a failed start without the path: a fixed text and
// the file's base name, the reason for a client that words it itself, and
// the full error as the detail.
func presetStartError(path string, err error) *Error {
	name := PresetFileName(path)
	e := &Error{Code: CodeFailed, Reason: PresetStartFailed, Message: "could not start: " + name, Detail: err.Error()}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		e.Reason, e.Message = PresetNotFound, "file not found: "+name
	case errors.Is(err, fs.ErrPermission):
		e.Reason, e.Message = PresetAccessDenied, "access denied: "+name
	}
	return e
}
