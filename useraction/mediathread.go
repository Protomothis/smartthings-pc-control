package useraction

// The thread that owns the system media session manager (#200).
//
// Windows keeps an event subscription for every session manager a process
// ever requested, even after its last reference is gone, and handles every
// timeline update (somebody seeking in a video) once per leftover, in this
// process and in the NPSMSvc service. The tray reads the media session
// every 3s, so a manager per read ended up burning whole CPU cores after a
// day. Hence one manager per process: it lives on one thread, every read
// and every media verb goes through that thread, and it is replaced only
// when it stopped working — rarely enough (see mayCreate) that an API that
// always fails cannot bring the leak back.
//
// Two rules follow from sharing a thread:
//
//   - nobody waits forever. A COM call that never returns blocks the
//     thread, so callers give up after a bounded wait, and at once while
//     the thread is known to be stuck.
//   - a media verb never runs behind its caller's back. A caller that gave
//     up may already have pressed the media key instead (mediaBackends),
//     and a "pause" arriving after that would start playback again. So a
//     verb is claimed (commit) right before it is sent, and giving up and
//     claiming exclude each other.

import (
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// sessionManager is the part of the WinRT session manager the readers use.
// It is created, used and closed on the media thread only.
type sessionManager interface {
	// CurrentSession is the session Windows shows in its media flyout, or
	// nil without an error when nothing is playing or paused anywhere.
	CurrentSession() (mediaSession, error)
	// Gone reports that the manager lost its other half without any call
	// saying so. It is asked before every use, so it must be cheap.
	Gone() bool
	Close()
}

const (
	// sessionManagerTimeout bounds RequestAsync, sessionCallTimeout every
	// other asynchronous call.
	sessionManagerTimeout = 1500 * time.Millisecond
	sessionCallTimeout    = 1000 * time.Millisecond

	// mediaVerbStart is how long a verb may wait to be sent: long enough to
	// request a manager first. Later than that its caller turns to the
	// media keys, and mediaCallBudget — the longest any caller waits — still
	// ends before the service gives up on the run after 3s.
	mediaVerbStart  = sessionManagerTimeout + 200*time.Millisecond
	mediaAnswerWait = sessionCallTimeout + 100*time.Millisecond
	mediaCallBudget = mediaVerbStart + mediaAnswerWait

	// mediaStuckAfter is when a call counts as lost and another thread takes
	// over; maxStuckThreads bounds how many may be lost at a time.
	mediaStuckAfter = time.Minute
	maxStuckThreads = 2

	// managerGap and managerWindow bound how often a manager is created;
	// see mayCreate.
	managerGap    = 30 * time.Second
	managerWindow = 24 * time.Hour
)

var (
	// errServerGone matches a call that failed because the Windows side of
	// the media session is gone, as opposed to an app refusing something.
	errServerGone = errors.New("the media session service is gone")
	// errMediaBusy means the caller gave up before anything was done for it.
	errMediaBusy = errors.New("the media session did not answer in time")
	// errMediaStuck is errMediaBusy without the wait: an earlier call has
	// not returned for longer than any caller waits.
	errMediaStuck = errors.New("the media session is not answering")
	// errVerbUnknown means a verb was sent and nobody knows whether the app
	// acted on it. No other backend may try it then: a second play/pause
	// undoes the first.
	errVerbUnknown = errors.New("the player may still act on the command")
)

// mediaThread runs calls on the one thread that owns the session manager.
type mediaThread struct {
	// enter prepares the thread for WinRT calls, create requests a
	// manager. Both run on the thread.
	enter  func() error
	create func() (sessionManager, error)

	mu     sync.Mutex
	worker *mediaWorker // nil until the first call
	stuck  int          // workers given up on whose call has not returned
	made   []time.Time  // when managers were created, within managerWindow
	// lastErr is why there is no manager; what callers get while the next
	// one has to wait.
	lastErr error
}

// media is the process's media thread; tests replace it.
var media = newMediaThread(enterMTA, newSessionManager)

func newMediaThread(enter func() error, create func() (sessionManager, error)) *mediaThread {
	return &mediaThread{enter: enter, create: create}
}

// mediaWorker is one OS thread and the manager on it. There is only ever
// one that takes calls.
type mediaWorker struct {
	// calls is unbuffered on purpose: a call still waiting belongs to its
	// caller, who takes it back just by leaving.
	calls chan *mediaCall
	// verbs is calls for the media verbs, which go before every waiting
	// read: a verb that waits too long turns into the play/pause toggle key,
	// and that starts playback when a paused player was to be paused.
	verbs chan *mediaCall
	dead  chan struct{} // closed when the worker ended, err says why
	err   error

	// Guarded by mediaThread.mu.
	busySince time.Time // zero while idle
	retired   bool      // replaced while stuck; ends once its call returns

	// Used on the thread only.
	mgr sessionManager
}

// next waits for the next call, a verb if there is one.
func (w *mediaWorker) next() *mediaCall {
	select {
	case c := <-w.verbs:
		return c
	default:
	}
	select {
	case c := <-w.verbs:
		return c
	case c := <-w.calls:
		return c
	}
}

// States of a mediaCall.
const (
	callPending int32 = iota
	callCommitted
	callAbandoned
)

// mediaCall is one caller's piece of work on the media thread.
type mediaCall struct {
	m        *mediaThread
	w        *mediaWorker // set once the thread took it
	run      func()
	state    atomic.Int32
	done     chan struct{}
	panicked *threadPanic
}

// commit claims the call for good: the caller waits for its outcome from
// here on. False means the caller has already left, and whatever cannot be
// taken back must not happen any more.
func (c *mediaCall) commit() bool {
	return c.state.CompareAndSwap(callPending, callCommitted) || c.state.Load() == callCommitted
}

func (c *mediaCall) abandon() bool {
	return c.state.CompareAndSwap(callPending, callAbandoned)
}

// threadPanic carries a panic from the media thread to the caller it was
// working for, where it does what it always did: a user-action run answers
// "failed" (dispatch), anything else crashes with a trace. The stack is
// part of the text because the crash would otherwise show only the caller.
type threadPanic struct {
	val   any
	stack []byte
}

func (p *threadPanic) Error() string {
	return fmt.Sprintf("%v\n\non the media thread:\n%s", p.val, p.stack)
}

// readOnMediaThread runs f, which only reads, on m's thread and returns
// what it returned. When f has not finished within mediaCallBudget the
// caller gets errMediaBusy and f's result, if there ever is one, is dropped.
func readOnMediaThread[T any](m *mediaThread, f func(*mediaCall) (T, error)) (T, error) {
	return onMediaThread(m, false, mediaCallBudget, f)
}

// verbOnMediaThread is readOnMediaThread for an f that sends a media verb:
// it goes before waiting reads, and has mediaVerbStart to commit.
func verbOnMediaThread[T any](m *mediaThread, f func(*mediaCall) (T, error)) (T, error) {
	return onMediaThread(m, true, mediaVerbStart, f)
}

func onMediaThread[T any](m *mediaThread, verb bool, giveUp time.Duration, f func(*mediaCall) (T, error)) (T, error) {
	// Written on the thread; read here only once done is closed.
	var (
		out  T
		err  error
		none T
	)
	c := &mediaCall{m: m, done: make(chan struct{})}
	c.run = func() { out, err = f(c) }

	w, werr := m.current()
	if werr != nil {
		return none, werr
	}
	queue := w.calls
	if verb {
		queue = w.verbs
	}
	timeout := time.NewTimer(giveUp)
	defer timeout.Stop()
	select {
	case queue <- c:
	case <-w.dead:
		return none, w.err
	case <-timeout.C:
		return none, errMediaBusy
	}
	select {
	case <-c.done:
	case <-timeout.C:
		if c.abandon() {
			return none, errMediaBusy
		}
		answer := time.NewTimer(mediaAnswerWait)
		defer answer.Stop()
		select {
		case <-c.done:
		case <-answer.C:
			return none, errVerbUnknown
		}
	}
	if c.panicked != nil {
		panic(c.panicked)
	}
	return out, err
}

// current is the worker that takes calls, started on first use.
func (m *mediaThread) current() (*mediaWorker, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.worker; w != nil {
		if w.busySince.IsZero() {
			return w, nil
		}
		busy := time.Since(w.busySince)
		if busy <= mediaCallBudget {
			return w, nil
		}
		if busy <= mediaStuckAfter || m.stuck >= maxStuckThreads {
			return nil, errMediaStuck
		}
		// A thread inside a system call cannot be stopped. Leave it behind;
		// it ends itself should the call ever return.
		w.retired = true
		m.stuck++
		m.lastErr = errMediaStuck
	}
	m.worker = &mediaWorker{calls: make(chan *mediaCall), verbs: make(chan *mediaCall), dead: make(chan struct{})}
	go m.serve(m.worker)
	return m.worker, nil
}

// serve is the media thread. It never unlocks the OS thread, so the thread
// goes with the goroutine instead of back to the Go scheduler.
func (m *mediaThread) serve(w *mediaWorker) {
	runtime.LockOSThread()
	defer close(w.dead)
	if w.err = m.enter(); w.err != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.worker == w {
			m.worker = nil // the next caller tries another thread
		}
		return
	}
	for {
		c := w.next()
		m.mu.Lock()
		w.busySince = time.Now()
		m.mu.Unlock()

		c.w = w
		m.exec(c)

		m.mu.Lock()
		w.busySince = time.Time{}
		retired := w.retired
		if retired {
			m.stuck--
		}
		m.mu.Unlock()
		if retired {
			w.err = errMediaStuck
			w.close()
			return
		}
	}
}

func (m *mediaThread) exec(c *mediaCall) {
	defer func() {
		if v := recover(); v != nil {
			// Whatever broke, do not go on with the same manager.
			m.drop(c.w, fmt.Errorf("panic: %v", v))
			c.panicked = &threadPanic{val: v, stack: debug.Stack()}
		}
		// A finished call is committed too: a caller whose time is up right
		// now must take the result, not turn to the keys.
		c.commit()
		close(c.done)
	}()
	c.run()
}

// session is the current media session, or nil when there is none, from
// the kept manager. Any failure of the manager itself replaces it — once
// right away, so a verb sent after the service restarted still reaches its
// player — while failures of the session returned here are the caller's.
// Of those only the playback status can cost the manager (noteStatus). A
// failed track read never does, not even "server gone": the track comes from
// the player, and one that has just exited gives those very codes for the
// few milliseconds it is still listed, on a manager that is fine.
func (c *mediaCall) session() (mediaSession, error) {
	w := c.w
	if w.mgr != nil && w.mgr.Gone() {
		c.m.drop(w, errServerGone)
	}
	for {
		fresh := w.mgr == nil
		if fresh {
			if err := c.m.renew(w); err != nil {
				return nil, err
			}
		}
		s, err := w.mgr.CurrentSession()
		if err == nil {
			return s, nil
		}
		c.m.drop(w, err)
		if fresh {
			return nil, err
		}
	}
}

// noteStatus judges a failure to read a session's playback status.
// Windows itself keeps the status, not the player, so a "server gone"
// there costs the manager; anything else is this session's trouble.
func (c *mediaCall) noteStatus(err error) {
	if errors.Is(err, errServerGone) {
		c.m.drop(c.w, err)
	}
}

// renew creates w's manager, or says why there is none while it is too
// early for the next one.
func (m *mediaThread) renew(w *mediaWorker) error {
	if err := m.mayCreate(); err != nil {
		return err
	}
	mgr, err := m.create()
	if err != nil {
		m.setLastErr(err)
		return err
	}
	w.mgr = mgr
	return nil
}

// mayCreate allows one more manager, or returns why the last one is gone.
//
// Every creation may leak a subscription, whatever its outcome, so with n
// managers in the last 24 hours the next one waits 30s·2^(n-1) after the
// last. One that broke once is back at once or within half a minute; one
// that never works is tried a dozen times a day, against 28,800 reads.
func (m *mediaThread) mayCreate() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.made = slices.DeleteFunc(m.made, func(t time.Time) bool { return now.Sub(t) >= managerWindow })
	if n := len(m.made); n > 0 && now.Sub(m.made[n-1]) < managerGap<<(n-1) {
		return m.lastErr
	}
	m.made = append(m.made, now)
	return nil
}

func (m *mediaThread) setLastErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastErr = err
}

// drop releases w's manager because of err.
func (m *mediaThread) drop(w *mediaWorker, err error) {
	m.setLastErr(err)
	w.close()
}

func (w *mediaWorker) close() {
	if mgr := w.mgr; mgr != nil {
		w.mgr = nil
		mgr.Close()
	}
}
