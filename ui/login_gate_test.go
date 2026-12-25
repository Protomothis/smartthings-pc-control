package ui

import (
	"errors"
	"sync"
	"testing"
	"testing/synctest"
)

// slowLoginAPI is a LocalLogin that blocks until release is closed.
type slowLoginAPI struct {
	maskingAPI
	release chan struct{}
}

func (a *slowLoginAPI) LocalLogin() error {
	<-a.release
	return a.maskingAPI.LocalLogin()
}

// A login that failed because the service did not answer (restarting) is
// tried again at once; only a refusal holds the next one back. The tray
// used to wait two minutes after every service restart.
func TestReloginHoldsOnlyAfterARefusal(t *testing.T) {
	u, api := maskedSetup(t, errors.New("dial tcp 127.0.0.1:5002: connection refused"))
	if u.relogin() {
		t.Fatal("an unreachable service logged in")
	}
	api.loginErr = nil
	if !u.relogin() || api.logins != 2 {
		t.Fatalf("not tried again after an unreachable service: logins %d", api.logins)
	}

	api.loginErr = realRefusal(t, "not_admin")
	if u.relogin() {
		t.Fatal("a refusal logged in")
	}
	api.loginErr = nil
	if u.relogin() || api.logins != 3 {
		t.Fatalf("a fresh refusal did not hold the next login: logins %d", api.logins)
	}
}

// Callers that come while a login runs wait for it and share its answer:
// trayexec's poll no longer gives up on the window's login.
func TestReloginSharesTheLoginUnderWay(t *testing.T) {
	u, _ := maskedSetup(t, nil)
	synctest.Test(t, func(t *testing.T) {
		api := &slowLoginAPI{maskingAPI: maskingAPI{configAPI: configAPI{cfg: baseConfig()}}, release: make(chan struct{})}
		u.api = api
		var wg sync.WaitGroup
		results := make([]bool, 3)
		for i := range results {
			wg.Go(func() { results[i] = u.relogin() })
		}
		synctest.Wait() // all three wait for the login or its answer
		close(api.release)
		wg.Wait()
		for i, ok := range results {
			if !ok {
				t.Errorf("caller %d got false", i)
			}
		}
		if api.logins != 1 {
			t.Errorf("logins %d, want one shared", api.logins)
		}
	})
}
