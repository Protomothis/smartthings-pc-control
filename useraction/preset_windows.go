package useraction

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/Protomothis/smartthings-pc-control/internal/systool"
)

func init() {
	Register(ActionPreset, handlePreset)
}

// presetLaunch is what CreateProcess gets for a program or script preset.
type presetLaunch struct {
	Exe     string // absolute path of the image to start
	CmdLine string // the complete command line, argv[0] included
	Dir     string // working directory
	// Target is the preset path itself (the script, for an interpreter).
	Target string
}

// cmdLineOf joins argv the way CommandLineToArgvW splits it back.
func cmdLineOf(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = syscall.EscapeArg(a)
	}
	return strings.Join(parts, " ")
}

// cmdQuote wraps one batch-file argument in double quotes, refusing the
// characters that cmd.exe would still interpret inside them.
func cmdQuote(s string) (string, bool) {
	if strings.ContainsAny(s, cmdUnsafe) {
		return "", false
	}
	return `"` + s + `"`, true
}

// buildPresetLaunch turns a program or script request into the process to
// start. systemRoot is the Windows directory (C:\Windows,
// systool.WindowsDir), where the interpreters live.
func buildPresetLaunch(req Request, systemRoot string) (presetLaunch, error) {
	if err := ValidatePresetLaunch(req.PresetType, req.Path, req.Args); err != nil {
		return presetLaunch{}, err
	}
	dir := windowsDir(req.Path)
	switch req.PresetType {
	case "program":
		return presetLaunch{
			Exe:     req.Path,
			CmdLine: cmdLineOf(append([]string{req.Path}, req.Args...)),
			Dir:     dir,
			Target:  req.Path,
		}, nil
	case "script":
		switch strings.ToLower(filepath.Ext(req.Path)) {
		case ".ps1":
			ps := systemRoot + `\System32\WindowsPowerShell\v1.0\powershell.exe`
			argv := append([]string{ps, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", req.Path}, req.Args...)
			return presetLaunch{Exe: ps, CmdLine: cmdLineOf(argv), Dir: dir, Target: req.Path}, nil
		case ".bat", ".cmd":
			cmd := systemRoot + `\System32\cmd.exe`
			// /s: strip exactly the outer pair of quotes and run the rest
			// as written. /d: no AutoRun commands. /v:off: "!" is literal.
			inner, _ := cmdQuote(req.Path)
			for _, a := range req.Args {
				q, _ := cmdQuote(a) // ValidatePresetLaunch refused the unquotable
				inner += " " + q
			}
			return presetLaunch{
				Exe:     cmd,
				CmdLine: syscall.EscapeArg(cmd) + ` /d /v:off /s /c "` + inner + `"`,
				Dir:     dir,
				Target:  req.Path,
			}, nil
		}
	}
	return presetLaunch{}, badArgs("preset: cannot launch type %q", req.PresetType)
}

// windowsDir is the folder part of a Windows path, independent of GOOS.
func windowsDir(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i > 0 {
		d := p[:i]
		if len(d) == 2 && d[1] == ':' {
			d += `\`
		}
		return d
	}
	return ""
}

// startProcess starts l detached, with the user's own environment.
// Replaced by the tests.
var startProcess = func(l presetLaunch) error {
	// An interpreter starts fine for a missing script and only complains in
	// its own window; say so here instead.
	if _, err := os.Stat(l.Target); err != nil {
		return err
	}
	cmd := &exec.Cmd{
		Path:        l.Exe,
		Args:        []string{l.Exe},
		Dir:         l.Dir,
		Env:         userEnviron(),
		SysProcAttr: &syscall.SysProcAttr{CmdLine: l.CmdLine},
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// openURL hands a validated url preset to Windows: an http/https URL opens
// in the default browser, an app link (steam://…, #137) in the app that
// registered its protocol.
// Replaced by the tests.
var openURL = func(u string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// ShellExecute wants an apartment; the browser it may start inherits
	// this process's environment, so give it the user's.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil {
		defer windows.CoUninitialize()
	}
	adoptUserEnviron()
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(u)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

// handlePreset starts the preset and answers {"ok":true,"started":true}
// without waiting for it. A failure never puts the path or the URL into
// the message (it reaches Telegram and SmartThings); see presetStartError.
func handlePreset(req Request) (map[string]any, error) {
	if req.PresetType == "url" {
		if err := openURL(req.Path); err != nil {
			// The URL may carry a token of its own: not even its host.
			return nil, &Error{Code: CodeFailed, Reason: PresetURLFailed, Message: "could not open the URL", Detail: err.Error()}
		}
		return map[string]any{"started": true}, nil
	}
	l, err := buildPresetLaunch(req, systool.WindowsDir())
	if err != nil {
		return nil, err
	}
	if err := startProcess(l); err != nil {
		return nil, presetStartError(req.Path, err)
	}
	return map[string]any{"started": true}, nil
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
