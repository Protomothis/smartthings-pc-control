package core

// state.json: what the service must know across restarts (#60, #173).

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

// StateFileName is the state file's name in its folder: next to the exe
// on Windows, /var/lib/smartthings-pc-control on Linux.
const StateFileName = "state.json"

// State is the content of state.json.
type State struct {
	// LastVersion is the Version of the previous run; a different current
	// Version means the binary was updated (system.updated).
	LastVersion string `json:"last_version"`
	// LastNotifiedTag is the newest release tag already announced with
	// system.update_available, so a 24h re-check stays silent.
	LastNotifiedTag string `json:"last_notified_tag,omitempty"`
	// CleanShutdown is set when the service handles a stop/shutdown and
	// cleared again on the next start (edge-driver doc §3.2): finding it
	// false at startup means the PC lost power instead of shutting down.
	CleanShutdown bool `json:"clean_shutdown"`
	// Schedule is the armed schedule, restored at the next start (#173).
	Schedule *SavedSchedule `json:"schedule,omitempty"`
	// DisplayIdle is the power plan's display timeouts while a screen off
	// has them at a second (#181), written back at the next start if the
	// service stopped first. Only the Windows client writes it.
	DisplayIdle *DisplayIdle `json:"display_idle,omitempty"`
}

// SavedSchedule is the armed schedule in state.json (#173), so a service
// restart (a reboot, an update) does not drop it.
type SavedSchedule struct {
	Command string    `json:"command"`
	Origin  string    `json:"origin"`
	At      time.Time `json:"at"`
}

// DisplayIdle is the plan's display timeouts before a screen off changed
// them (Windows, #181), in state.json until they are written back.
type DisplayIdle struct {
	Scheme   string         `json:"scheme"`
	Settings []DisplayValue `json:"settings"`
}

// DisplayValue is one display timeout of DisplayIdle.
type DisplayValue struct {
	Setting string `json:"setting"`
	AC      uint32 `json:"ac"`
	DC      uint32 `json:"dc"`
}

// LoadState reads path; a missing or unreadable file, or path "", is an
// empty state. A file that does not parse is logged through logf.
func LoadState(path string, logf func(string, ...any)) State {
	var st State
	if path == "" {
		return st
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		if logf != nil {
			logf("WARNING: %s 파싱 실패 (무시): %v", StateFileName, err)
		}
		return State{}
	}
	return st
}

// SaveState writes st to path, private like config.json (#131); path ""
// is a no-op.
func SaveState(path string, st State) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return config.WritePrivateFile(path, data)
}

// StateFile serialises state.json access between the start, the schedule
// slot, the update checker and the stop. Hold its lock around a
// LoadState/SaveState pair; the methods below take it themselves.
type StateFile struct {
	sync.Mutex
	// Log reports a file that cannot be parsed or saved.
	Log func(format string, args ...any)
}

func (f *StateFile) logf(format string, args ...any) {
	if f.Log != nil {
		f.Log(format, args...)
	}
}

// Load is LoadState with f's log; the caller holds the lock.
func (f *StateFile) Load(path string) State { return LoadState(path, f.logf) }

// update loads path, lets change edit the state and saves it when change
// reports a change. A save failure is logged with what it costs (lost).
func (f *StateFile) update(path, lost string, change func(*State) bool) {
	f.Lock()
	defer f.Unlock()
	st := f.Load(path)
	if !change(&st) {
		return
	}
	if err := SaveState(path, st); err != nil {
		f.logf("WARNING: %s 저장 실패%s: %v", StateFileName, lost, err)
	}
}

// MarkCleanShutdown records that this stop was orderly. Called next to
// power.stopping, so a crash or power cut never gets the flag.
func (f *StateFile) MarkCleanShutdown(path string) {
	f.update(path, "", func(st *State) bool {
		if st.CleanShutdown {
			return false
		}
		st.CleanShutdown = true
		return true
	})
}

// TakeCleanShutdown reads the flag and clears it in the file, so the next
// start only sees it when that start's predecessor stopped cleanly.
func (f *StateFile) TakeCleanShutdown(path string) bool {
	clean := false
	f.update(path, "", func(st *State) bool {
		clean = st.CleanShutdown
		st.CleanShutdown = false
		return clean
	})
	return clean
}

// IsReleaseVersion reports whether v is a tagged build ("v1.2.3"); "dev"
// and "" never take part in version comparisons.
func IsReleaseVersion(v string) bool {
	_, ok := release.ParseVersion(v)
	return ok
}

// RecordVersion compares version with state.json's last_version, emits
// system.updated when a previous, different version is recorded, and then
// stores version. Non-release versions leave the file untouched. Reports
// whether an event was emitted.
func (f *StateFile) RecordVersion(path, version string, emit EmitFunc) bool {
	if !IsReleaseVersion(version) {
		return false
	}
	updated := false
	f.update(path, "", func(st *State) bool {
		updated = st.LastVersion != "" && st.LastVersion != version
		if updated {
			f.logf("Version changed: %s → %s", st.LastVersion, version)
			emit("system", "updated", map[string]string{
				"version":  version,
				"previous": st.LastVersion,
			})
		}
		if st.LastVersion == version {
			return false
		}
		st.LastVersion = version
		return true
	})
	return updated
}
