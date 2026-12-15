package proxmox

// The daemon side: proxmox.json is read again when it changes (every
// 10 s), the node is detected again every 30 s, and while the extension is
// on the guests are polled every 30 s and the token's privileges every
// 5 minutes. Everything the surfaces show comes from this memory; nothing
// asks the API at a host shutdown.

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveapi"
)

const (
	tickEvery   = 10 * time.Second
	detectEvery = 30 * time.Second
	pollEvery   = 30 * time.Second
	permsEvery  = 5 * time.Minute
	// staleAfter: an older guest list is shown with its age.
	staleAfter  = 2 * time.Minute
	pollTimeout = 10 * time.Second
)

// state is what the daemon knows; Ext.mu guards it.
type state struct {
	cfg      Config
	cfgErr   error
	cfgStamp fileStamp
	loaded   bool

	det Detection

	guests   []pveapi.Guest
	guestsAt time.Time // zero before the first successful poll
	pollErr  error

	perms    pveapi.Permissions
	permsAt  time.Time
	permsErr error

	// busy are the guests with a start or shutdown in flight.
	busy map[int]string
}

// clock is when the loop last did each thing.
type clock struct {
	detectAt time.Time
	pollAt   time.Time
}

// fileStamp tells a rewritten proxmox.json from the one already read.
type fileStamp struct {
	mod  time.Time
	size int64
	ok   bool
}

func stampOf(path string) fileStamp {
	fi, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{mod: fi.ModTime(), size: fi.Size(), ok: true}
}

// Start implements cmd/linux's Extension: the loop until stop closes.
func (e *Ext) Start(stop <-chan struct{}) {
	e.tick(true)
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			e.tick(false)
		}
	}
}

// tick is one round of the loop; first forces every step.
func (e *Ext) tick(first bool) {
	now := e.now()
	reloaded := e.reload(first)
	e.mu.Lock()
	detectDue := first || reloaded || now.Sub(e.clock.detectAt) >= detectEvery
	e.mu.Unlock()
	if detectDue {
		e.detect()
	}
	e.mu.Lock()
	cfg, det := e.st.cfg, e.st.det
	pollDue := reloaded || now.Sub(e.clock.pollAt) >= pollEvery
	e.mu.Unlock()
	if cfg.Enabled && cfg.HasToken() && det.Ready() && pollDue {
		e.poll(context.Background())
	}
}

// reload reads proxmox.json when it changed (or force); true when the
// settings that matter to the loop changed.
func (e *Ext) reload(force bool) bool {
	path := filepath.Join(e.dir, FileName)
	stamp := stampOf(path)
	e.mu.Lock()
	same := e.st.loaded && stamp == e.st.cfgStamp
	e.mu.Unlock()
	if same && !force {
		return false
	}
	cfg, err := LoadConfig(e.dir)
	e.mu.Lock()
	old, was := e.st.cfg, e.st.loaded
	e.st.cfg, e.st.cfgErr, e.st.cfgStamp, e.st.loaded = cfg, err, stamp, true
	changed := !was || old.Enabled != cfg.Enabled || old.TokenID != cfg.TokenID || old.TokenSecret != cfg.TokenSecret || old.APIURL != cfg.APIURL
	if changed {
		// Another token: what the old one saw is no longer true.
		e.st.guests, e.st.guestsAt, e.st.pollErr = nil, time.Time{}, nil
	}
	if changed {
		e.st.perms, e.st.permsAt, e.st.permsErr = nil, time.Time{}, nil
	} else if !same {
		// Any rewrite of the file may come with new PVE rights (proxmox
		// power on|off changes the token's ACL, then the file): the next
		// tick or action asks again; the view keeps the last answer till then.
		e.st.permsAt = time.Time{}
	}
	e.mu.Unlock()
	if err != nil {
		e.logf("Proxmox: %v (extension off until it is fixed)", err)
	}
	if was && old.Enabled != cfg.Enabled {
		e.logf("Proxmox: extension %s", map[bool]string{true: "turned on", false: "turned off"}[cfg.Enabled])
		e.changed()
	}
	return changed
}

// detect looks at the node again and logs a change of state.
func (e *Ext) detect() {
	d := Detect(e.root)
	e.mu.Lock()
	old := e.st.det
	e.st.det, e.clock.detectAt = d, e.now()
	enabled := e.st.cfg.Enabled
	e.mu.Unlock()
	if old.State == d.State {
		return
	}
	switch d.State {
	case StateReady:
		e.logf("Proxmox: VE %s, node %s ready (extension %s)", d.Version, d.Node, onOff(enabled))
	case StateNotReady:
		e.logf("Proxmox: VE %s found but not ready: %s; looking again every %v", d.Version, d.Reason, detectEvery)
	case StateAbsent:
		if old.State != "" {
			e.logf("Proxmox: VE no longer found")
		}
	}
	if old.State != "" {
		e.changed() // /guests comes and goes with readiness
	}
}

// poll asks the API for the guests (and the privileges when due) and
// keeps the answer or the error.
func (e *Ext) poll(ctx context.Context) {
	e.mu.Lock()
	cfg, det := e.st.cfg, e.st.det
	permsDue := e.st.permsAt.IsZero() || e.now().Sub(e.st.permsAt) >= permsEvery
	oldErr := pveapi.CodeOf(e.st.pollErr)
	e.clock.pollAt = e.now()
	e.mu.Unlock()
	c := e.newAPI(cfg)
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	var perms pveapi.Permissions
	var permsErr error
	if permsDue {
		perms, permsErr = checkTokenPerms(ctx, c)
	}
	guests, err := c.Guests(ctx, det.Node)
	sort.Slice(guests, func(i, j int) bool { return guests[i].VMID < guests[j].VMID })
	e.mu.Lock()
	if permsDue {
		e.st.perms, e.st.permsAt, e.st.permsErr = perms, e.now(), permsErr
	}
	if err == nil {
		e.st.guests, e.st.guestsAt, e.st.pollErr = guests, e.now(), nil
	} else {
		e.st.pollErr = err
	}
	e.mu.Unlock()
	if code := pveapi.CodeOf(err); code != oldErr {
		if err != nil {
			e.logf("Proxmox: guest list failed: %v", err)
		} else {
			e.logf("Proxmox: guest list read (%d guests)", len(guests))
		}
	}
	if permsErr != nil && codeOf(permsErr) == codeTooBroad {
		e.logf("Proxmox: %v", permsErr)
	}
}

// snapshot is a copy of the state for one answer.
func (e *Ext) snapshot() state {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.st
	s.guests = append([]pveapi.Guest(nil), e.st.guests...)
	return s
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
