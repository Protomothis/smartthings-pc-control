package useraction

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// fakeManager is a session manager whose current session is sess.
type fakeManager struct {
	sess   *fakeSession // nil: no session
	err    error
	gone   bool
	block  chan struct{} // CurrentSession waits for it, like a stuck COM call
	closed atomic.Bool
}

func (f *fakeManager) CurrentSession() (mediaSession, error) {
	if f.block != nil {
		<-f.block
	}
	if f.err != nil || f.sess == nil {
		return nil, f.err
	}
	return f.sess, nil
}
func (f *fakeManager) Gone() bool { return f.gone }
func (f *fakeManager) Close()     { f.closed.Store(true) }

// fakeMediaThread is a media thread whose only manager is mgr, or that
// fails to create one with err.
func fakeMediaThread(mgr *fakeManager, err error) *mediaThread {
	return newMediaThread(func() error { return nil }, func() (sessionManager, error) {
		if err != nil {
			return nil, err
		}
		return mgr, nil
	})
}

func useMedia(t *testing.T, m *mediaThread) {
	t.Helper()
	saved := media
	media = m
	t.Cleanup(func() { media = saved })
}

// managers is a media thread that creates the managers of next in turn,
// the last one over and over, and counts them. Use it inside a synctest
// bubble: every wait then takes no real time.
type managers struct {
	*mediaThread
	created, threads atomic.Int32
}

func useManagers(t *testing.T, next ...*fakeManager) *managers {
	t.Helper()
	ms := &managers{}
	ms.mediaThread = newMediaThread(
		func() error { ms.threads.Add(1); return nil },
		func() (sessionManager, error) {
			return next[min(int(ms.created.Add(1)), len(next))-1], nil
		})
	useMedia(t, ms.mediaThread)
	// The thread runs for good; a bubble has to end empty.
	t.Cleanup(func() {
		synctest.Wait()
		ms.mu.Lock()
		w := ms.worker
		if w != nil {
			w.retired = true
			ms.stuck++
		}
		ms.mu.Unlock()
		if w != nil {
			_, _ = readOnMediaThread(ms.mediaThread, func(*mediaCall) (int, error) { return 0, nil })
		}
	})
	return ms
}

// Every manager ever requested costs CPU until the process ends (#200), so
// however many reads and verbs there are, they share one.
func TestMediaCallsShareOneManager(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &fakeSession{aumid: "Spotify.exe", status: MediaPlaying}
		ms := useManagers(t, &fakeManager{sess: s})
		for range 200 {
			if np, err := ReadNowPlaying(); err != nil || np.Status != MediaPlaying {
				t.Fatalf("read: %+v, %v", np, err)
			}
			if handled, _, err := sendSessionMedia("next"); !handled || err != nil {
				t.Fatalf("next: %v, %v", handled, err)
			}
		}
		if n := ms.created.Load(); n != 1 || len(s.sent) != 200 {
			t.Errorf("%d managers for 200 reads and %d verbs, want 1", n, len(s.sent))
		}
	})
}

// Which failures cost the manager: its own, and the service being gone. An
// app that refuses or stalls does not.
func TestManagerRecovery(t *testing.T) {
	gone := fmt.Errorf("RPC_S_SERVER_UNAVAILABLE: %w", errServerGone)
	stalled := errors.New("TryGetMediaPropertiesAsync: no result within 1s")
	cases := []struct {
		name string
		// breakIt makes the first manager fail after a good read.
		breakIt func(m *fakeManager)
		// failedReads is how many reads fail before the new manager serves.
		failedReads int
		created     int32
	}{
		{"nothing wrong", func(m *fakeManager) {}, 0, 1},
		{"manager call fails", func(m *fakeManager) { m.err = gone }, 0, 2},
		{"manager call fails otherwise", func(m *fakeManager) { m.err = errors.New("E_FAIL") }, 0, 2},
		{"service process ended, no error", func(m *fakeManager) { m.gone, m.sess = true, nil }, 0, 2},
		{"status: service gone", func(m *fakeManager) { m.sess.statusErr = gone }, 1, 2},
		{"status: other error", func(m *fakeManager) { m.sess.statusErr = errors.New("E_FAIL") }, 3, 1},
		{"track: app stalls", func(m *fakeManager) { m.sess.propsErr = stalled }, 0, 1},
		// What a player that has just exited answers, too.
		{"track: server gone", func(m *fakeManager) { m.sess.propsErr = gone }, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first := &fakeManager{sess: &fakeSession{status: MediaPlaying}}
				ms := useManagers(t, first, &fakeManager{sess: &fakeSession{status: MediaPlaying}})
				if _, err := ReadNowPlaying(); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Hour)
				c.breakIt(first)
				failed := 0
				for range 3 {
					if np, err := ReadNowPlaying(); err != nil {
						failed++
					} else if np.Status != MediaPlaying {
						t.Errorf("read %+v", np)
					}
				}
				if n := ms.created.Load(); failed != c.failedReads || n != c.created {
					t.Errorf("%d reads failed, %d managers; want %d, %d", failed, n, c.failedReads, c.created)
				}
				if first.closed.Load() != (c.created == 2) {
					t.Errorf("first manager closed: %v", first.closed.Load())
				}
			})
		})
	}
}

// Something that fails on every read must not bring back a manager per
// read (#200): a day of 3s checks gets by with a handful.
func TestManagerRecreationIsBounded(t *testing.T) {
	gone := fmt.Errorf("RPC_E_DISCONNECTED: %w", errServerGone)
	cases := map[string]struct {
		mgr  *fakeManager
		most int32
	}{
		"manager call": {&fakeManager{err: gone}, 14},
		"service ends": {&fakeManager{gone: true}, 14},
		"status":       {&fakeManager{sess: &fakeSession{statusErr: gone}}, 14},
		"track":        {&fakeManager{sess: &fakeSession{status: MediaPlaying, propsErr: gone}}, 1},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ms := useManagers(t, c.mgr)
				for range int(24 * time.Hour / (3 * time.Second)) {
					_, _ = ReadNowPlaying()
					time.Sleep(3 * time.Second)
				}
				if n := ms.created.Load(); n > c.most {
					t.Errorf("%d managers in a day, want at most %d", n, c.most)
				}
				// It is still being tried, though.
				*c.mgr = fakeManager{sess: &fakeSession{status: MediaPaused}}
				time.Sleep(24 * time.Hour)
				if np, err := ReadNowPlaying(); err != nil || np.Status != MediaPaused {
					t.Errorf("after the API came back: %+v, %v", np, err)
				}
			})
		})
	}
}

// A caller that gives up on a verb falls back to the media keys, so the
// verb must not reach the player afterwards, wherever it was waiting.
func TestAbandonedVerbNeverRuns(t *testing.T) {
	for _, queued := range []bool{true, false} {
		t.Run(fmt.Sprintf("queued=%v", queued), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &fakeSession{status: MediaPlaying}
				block := make(chan struct{})
				useManagers(t, &fakeManager{sess: s, block: block})
				if queued {
					go ReadNowPlaying() // holds the thread; the verb waits behind it
					synctest.Wait()
				}
				start := time.Now()
				handled, _, err := sendSessionMedia("playpause")
				if handled || err == nil || errors.Is(err, errVerbUnknown) {
					t.Errorf("handled %v, %v; want an error the keys may follow", handled, err)
				}
				if waited := time.Since(start); waited > mediaVerbStart {
					t.Errorf("gave up after %v, want %v", waited, mediaVerbStart)
				}
				close(block)
				time.Sleep(time.Minute)
				if len(s.sent) != 0 {
					t.Errorf("sent %v after the caller had left", s.sent)
				}
			})
		})
	}
}

// A verb goes before the reads that are waiting: behind two of them, each a
// second long because the player stalls its track, it would give up and
// "pause" would press the toggle key on a player that is paused already.
func TestVerbGoesBeforeWaitingReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useManagers(t, &fakeManager{sess: &fakeSession{status: MediaPaused, propsDelay: sessionCallTimeout}})
		for range 4 {
			go ReadNowPlaying()
		}
		synctest.Wait()
		if handled, fields, err := sendSessionMedia("pause"); !handled || err != nil || fields["status"] != MediaPaused {
			t.Errorf("pause: %v, %v, %v; want it handled by the session", handled, fields, err)
		}
		time.Sleep(time.Minute)
	})
}

// Once a verb is on its way nobody can take it back: the caller waits for
// the answer and, without one, says that the verb may still take effect.
func TestSentVerbWithoutAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &fakeSession{status: MediaPlaying, controlBlock: make(chan struct{})}
		useManagers(t, &fakeManager{sess: s})
		start := time.Now()
		handled, _, err := sendSessionMedia("playpause")
		if handled || !errors.Is(err, errVerbUnknown) {
			t.Errorf("handled %v, %v; want errVerbUnknown", handled, err)
		}
		var ue *Error
		if !errors.As(err, &ue) || ue.Code != CodeFailed {
			t.Errorf("error %v has no code for the client", err)
		}
		if waited := time.Since(start); waited > mediaCallBudget || mediaCallBudget >= 3*time.Second {
			t.Errorf("waited %v of %v; the service waits 3s", waited, mediaCallBudget)
		}
		close(s.controlBlock)
	})
}

// A call that never returns costs its callers a bounded wait and the
// process a bounded number of threads, and reads work again on a new one.
func TestStuckMediaCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		stuck := &fakeManager{block: block}
		ms := useManagers(t, stuck)
		start := time.Now()
		if _, steps, err := ReadNowPlayingSteps(); err == nil || steps.Open != mediaCallBudget {
			t.Errorf("read: %+v, %v", steps, err)
		}
		if waited := time.Since(start); waited != mediaCallBudget {
			t.Errorf("first read waited %v", waited)
		}
		time.Sleep(time.Second)
		start = time.Now()
		if _, err := ReadNowPlaying(); err == nil || time.Since(start) != 0 {
			t.Errorf("read while stuck: %v after %v, want an error at once", err, time.Since(start))
		}
		for range 2000 {
			_, _ = ReadNowPlaying()
			time.Sleep(3 * time.Second)
		}
		if n := ms.threads.Load(); n != 1+maxStuckThreads {
			t.Errorf("%d threads, want %d", n, 1+maxStuckThreads)
		}
		close(block)
		synctest.Wait()
		if np, err := ReadNowPlaying(); err != nil || np.Status != MediaNone {
			t.Errorf("after the calls returned: %+v, %v", np, err)
		}
	})
}

// A panic on the media thread belongs to the caller it was working for: a
// user-action run answers "failed", and the thread goes on.
func TestMediaThreadPanic(t *testing.T) {
	s := &fakeSession{status: MediaPlaying, statusPanic: "boom"}
	withFakeSession(t, s, nil)
	func() {
		defer func() {
			err, _ := recover().(error)
			if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "fakeSession).Status") {
				t.Errorf("recovered %v, want the panic with its own stack", err)
			}
		}()
		_, _ = ReadNowPlaying()
	}()
	saved := lookup(ActionMedia)
	handlersMu.Lock()
	handlers[ActionMedia] = func(Request) (map[string]any, error) { _, err := ReadNowPlaying(); return nil, err }
	handlersMu.Unlock()
	t.Cleanup(func() {
		handlersMu.Lock()
		defer handlersMu.Unlock()
		if handlers[ActionMedia] = saved; saved == nil {
			delete(handlers, ActionMedia)
		}
	})
	media.mu.Lock()
	media.made = nil // let the next call have a manager at once
	media.mu.Unlock()
	_, err := dispatch([]string{"media", "info"})
	if err == nil || err.Error() != "failed: media: panic: boom" {
		t.Errorf("dispatch: %v", err)
	}
}
