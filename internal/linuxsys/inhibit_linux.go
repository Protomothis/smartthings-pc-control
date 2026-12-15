package linuxsys

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// inhibitSettle is how long HoldIdle waits for systemd-inhibit to fail:
// it asks logind first and only then starts its child, so a refused
// Inhibit call ends the process within this time.
const inhibitSettle = 500 * time.Millisecond

// releaseWait bounds the SIGTERM before Release sends SIGKILL.
const releaseWait = 2 * time.Second

// IdleInhibitor is a logind idle inhibitor held by a systemd-inhibit child
// process (`systemd-inhibit --what=idle --mode=block … sleep infinity`).
// logind drops the lock when the process ends, so nothing outlives it: a
// Release, the daemon's stop (systemd kills the unit's control group) or
// the daemon dying (Pdeathsig) all end it.
type IdleInhibitor struct {
	cmd    *exec.Cmd
	done   chan struct{}
	stderr bytes.Buffer
	once   sync.Once
}

// HoldIdle starts the inhibitor; who and why are what `systemd-inhibit
// --list` shows. An error means logind refused it or a tool is missing.
func HoldIdle(who, why string) (*IdleInhibitor, error) {
	inhibit, err := toolPath("systemd-inhibit", fileExists)
	if err != nil {
		return nil, err
	}
	sleep, err := toolPath("sleep", fileExists)
	if err != nil {
		return nil, err
	}
	h := &IdleInhibitor{done: make(chan struct{})}
	// Not CommandContext: the lock lives until Release, not a request.
	h.cmd = exec.Command(inhibit, idleInhibitArgs(sleep, who, why)...) //nolint:gosec,noctx // fixed absolute tool paths, no shell; lives until Release
	h.cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	h.cmd.Stderr = &h.stderr
	// Its own process group, so Release reaches the sleep child too; and
	// SIGTERM to it should this daemon die without a Release.
	h.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	if err := h.cmd.Start(); err != nil {
		return nil, fmt.Errorf("systemd-inhibit: %w", err)
	}
	go func() {
		_ = h.cmd.Wait()
		close(h.done)
	}()
	select {
	case <-h.done:
		return nil, h.exitError()
	case <-time.After(inhibitSettle):
		return h, nil
	}
}

// Done closes when the process has ended, by Release or on its own.
func (h *IdleInhibitor) Done() <-chan struct{} { return h.done }

// Err describes why the process ended; nil while it runs.
func (h *IdleInhibitor) Err() error {
	select {
	case <-h.done:
		return h.exitError()
	default:
		return nil
	}
}

// exitError is only read after done closed (Wait has returned), so the
// stderr buffer and ProcessState are no longer written.
func (h *IdleInhibitor) exitError() error {
	msg := "exited"
	if st := h.cmd.ProcessState; st != nil {
		msg = st.String()
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(h.stderr.String()), "\n"); line != "" {
		msg += ": " + truncate(line)
	}
	return errors.New("systemd-inhibit " + msg)
}

// Release ends the process group (SIGTERM, SIGKILL after releaseWait) and
// waits for it, which drops the lock. Safe to call more than once.
func (h *IdleInhibitor) Release() error {
	var err error
	h.once.Do(func() {
		select {
		case <-h.done:
			return
		default:
		}
		pgid := h.cmd.Process.Pid
		if e := syscall.Kill(-pgid, syscall.SIGTERM); e != nil && !errors.Is(e, syscall.ESRCH) {
			err = fmt.Errorf("systemd-inhibit: SIGTERM: %w", e)
		}
		select {
		case <-h.done:
			return
		case <-time.After(releaseWait):
		}
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-h.done
	})
	return err
}
