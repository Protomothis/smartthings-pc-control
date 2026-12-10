package main

// The desktop side of the Linux client (#185, idea from #187): on a host
// with a local graphical session (a Linux desktop or laptop) the client
// also locks the sessions and keeps the machine awake. Without one — a
// server, a Proxmox host, a desktop at its login screen — it is exactly
// the headless client: features [] and those commands 501 unsupported.

import (
	"context"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/linuxsys"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
)

const (
	// sessionTTL is how long one logind reading is trusted. The driver
	// polls every 10–30 s and each status build asks twice (features and
	// the session block), so a reading serves a build or two; a log-in or
	// log-out shows within this time plus a poll.
	sessionTTL = 5 * time.Second
	// sessionTimeout bounds one reading (two or three loginctl calls).
	sessionTimeout = 3 * time.Second
)

// desktopFeatures are the status features a local graphical session
// brings: the driver keeps such a Linux device off the server profile.
var desktopFeatures = []string{"awake", "lock"}

// desktop tracks the local graphical session, cached for ttl.
type desktop struct {
	find func(ctx context.Context) (linuxsys.Session, bool, error)
	now  func() time.Time
	ttl  time.Duration
	// onGone runs (outside the lock) when a session that was there is
	// gone: keep-awake ends with it.
	onGone func()

	mu      sync.Mutex
	checked time.Time
	sess    linuxsys.Session
	present bool
	lastErr string
}

// current is the local graphical session, ok false when there is none.
func (d *desktop) current() (linuxsys.Session, bool) {
	d.mu.Lock()
	if !d.checked.IsZero() && d.now().Sub(d.checked) < d.ttl {
		s, ok := d.sess, d.present
		d.mu.Unlock()
		return s, ok
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionTimeout)
	s, ok, err := d.find(ctx)
	cancel()
	d.checked = d.now()
	was, wasUser := d.present, d.sess.User
	d.sess, d.present = s, ok
	if err != nil {
		// Logged once per distinct error: the driver polls every few
		// seconds and a host without logind answers the same each time.
		if msg := err.Error(); msg != d.lastErr {
			logx.Printf("Desktop: graphical session unknown (%v)", err)
			d.lastErr = msg
		}
	} else {
		d.lastErr = ""
	}
	d.mu.Unlock()
	switch {
	case ok && !was:
		logx.Printf("Desktop: graphical session %s (%s, %s); lock and keep-awake offered", s.ID, s.Type, s.User)
	case !ok && was:
		logx.Printf("Desktop: graphical session of %s gone; lock and keep-awake withdrawn", wasUser)
		if d.onGone != nil {
			d.onGone()
		}
	}
	return s, ok
}

// watchDesktop looks at the session and the keep-awake period every
// interval until stop closes, so a log-in, a log-out or a period that ran
// out during sleep is noticed without a status poll.
func (a *agent) watchDesktop(stop <-chan struct{}, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			a.desk.current()
			a.awake.Tick()
		}
	}
}

// presentNow reports whether there is a local graphical session.
func (d *desktop) presentNow() bool {
	_, ok := d.current()
	return ok
}
