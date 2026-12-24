package useraction

import (
	"errors"
	"reflect"
	"testing"
	"unsafe"
)

// withFakeSendInput records what the handler would have pressed.
func withFakeSendInput(t *testing.T, ret uint32, err error) *[][]keyboardInput {
	t.Helper()
	var calls [][]keyboardInput
	saved := sendInput
	sendInput = func(in []keyboardInput) (uint32, error) {
		calls = append(calls, append([]keyboardInput(nil), in...))
		if ret == ^uint32(0) {
			return uint32(len(in)), nil
		}
		return ret, err
	}
	t.Cleanup(func() { sendInput = saved })
	return &calls
}

func TestMediaKeyTable(t *testing.T) {
	want := map[string]uint16{
		"playpause": 0xB3, // VK_MEDIA_PLAY_PAUSE
		"play":      0xB3, // no playback state: play and pause share the toggle
		"pause":     0xB3,
		"stop":      0xB2, // VK_MEDIA_STOP
		"next":      0xB0, // VK_MEDIA_NEXT_TRACK
		"prev":      0xB1, // VK_MEDIA_PREV_TRACK
	}
	if !reflect.DeepEqual(mediaKeyVK, want) {
		t.Errorf("mediaKeyVK = %v, want %v", mediaKeyVK, want)
	}
	// Every verb the parser accepts has a key.
	for _, k := range MediaKeys {
		if _, ok := mediaKeyVK[k]; !ok {
			t.Errorf("media verb %q has no key", k)
		}
	}
}

func TestMediaHandlerSendsDownUp(t *testing.T) {
	calls := withFakeSendInput(t, ^uint32(0), nil)
	m, line, code := runMain(t, "media", "next")
	if code != 0 || line != `{"ok":true,"media":"next","via":"keys"}` {
		t.Fatalf("exit %d, %s (%v)", code, line, m)
	}
	if len(*calls) != 1 {
		t.Fatalf("SendInput called %d times, want once", len(*calls))
	}
	in := (*calls)[0]
	want := []keyboardInput{
		{typ: inputKeyboard, ki: keybdInput{wVk: vkMediaNextTrack, dwFlags: keyeventfExtendedKey}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkMediaNextTrack, dwFlags: keyeventfExtendedKey | keyeventfKeyUp}},
	}
	if !reflect.DeepEqual(in, want) {
		t.Errorf("inputs = %+v, want %+v", in, want)
	}
}

func TestMediaHandlerBlocked(t *testing.T) {
	withFakeSendInput(t, 0, errors.New("Access is denied."))
	if m, _, code := runMain(t, "media", "playpause"); code != 1 || m["error"] != CodeFailed {
		t.Errorf("blocked SendInput: exit %d, %v; want failed", code, m)
	}
}

// The session backend (#117) comes first and the keys last.
func TestMediaBackendsDefaultOrder(t *testing.T) {
	var names []string
	for _, b := range mediaBackends {
		names = append(names, b.name)
	}
	if !reflect.DeepEqual(names, []string{"session", "keys"}) {
		t.Errorf("mediaBackends = %v, want [session keys]", names)
	}
}

// A backend in front of the keys (the WinRT session manager of #117) wins
// when it handles the verb and falls back to the keys when it does not or
// fails.
func TestMediaBackendOrder(t *testing.T) {
	calls := withFakeSendInput(t, ^uint32(0), nil)
	saved := mediaBackends
	t.Cleanup(func() { mediaBackends = saved })
	keys := saved[len(saved)-1:]

	var result struct {
		handled bool
		err     error
	}
	var got []string
	session := mediaBackend{name: "session", send: func(verb string) (bool, map[string]any, error) {
		got = append(got, verb)
		return result.handled, map[string]any{"status": "paused", "app": "Spotify"}, result.err
	}}
	mediaBackends = append([]mediaBackend{session}, keys...)

	result.handled = true
	if _, line, code := runMain(t, "media", "pause"); code != 0 || line != `{"ok":true,"app":"Spotify","media":"pause","status":"paused","via":"session"}` {
		t.Errorf("session handles: exit %d, %s", code, line)
	}
	if len(*calls) != 0 {
		t.Error("the keys were pressed although the session backend handled it")
	}

	result.handled = false
	if _, line, code := runMain(t, "media", "pause"); code != 0 || line != `{"ok":true,"media":"pause","via":"keys"}` {
		t.Errorf("no session: exit %d, %s", code, line)
	}
	result.err = Failed("WinRT: boom")
	if _, line, code := runMain(t, "media", "next"); code != 0 || line != `{"ok":true,"media":"next","via":"keys"}` {
		t.Errorf("session error: exit %d, %s", code, line)
	}
	if len(got) != 3 || len(*calls) != 2 {
		t.Errorf("session saw %v, keys pressed %d times", got, len(*calls))
	}

	// The player may have acted on it already: a key press on top would
	// undo a play/pause (#200).
	result.err = errors.Join(Failed("no answer"), errVerbUnknown)
	if m, _, code := runMain(t, "media", "playpause"); code != 1 || m["error"] != CodeFailed || len(*calls) != 2 {
		t.Errorf("outcome unknown: exit %d, %v, keys pressed %d times", code, m, len(*calls))
	}
	result.err = Failed("WinRT: boom")

	// Nobody handles it: the last error, or unsupported without one.
	mediaBackends = []mediaBackend{session}
	if m, _, code := runMain(t, "media", "stop"); code != 1 || m["error"] != CodeFailed {
		t.Errorf("all failed: exit %d, %v", code, m)
	}
	result.err = nil
	if m, _, code := runMain(t, "media", "stop"); code != 1 || m["error"] != CodeUnsupported {
		t.Errorf("none handled: exit %d, %v", code, m)
	}
}

// SendInput rejects a cbSize other than sizeof(INPUT).
func TestInputLayout(t *testing.T) {
	want := uintptr(28)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 40
	}
	if got := unsafe.Sizeof(keyboardInput{}); got != want {
		t.Errorf("sizeof(INPUT) = %d, want %d", got, want)
	}
}

// With a session the verb never reaches the keys.
func TestMediaHandlerViaSession(t *testing.T) {
	keys := withFakeSendInput(t, ^uint32(0), nil)
	withFakeSession(t, &fakeSession{aumid: "Chrome", status: MediaPaused}, nil)
	if _, line, code := runMain(t, "media", "play"); code != 0 || line != `{"ok":true,"app":"Chrome","media":"play","status":"playing","via":"session"}` {
		t.Errorf("exit %d, %s", code, line)
	}
	if len(*keys) != 0 {
		t.Error("a media key was pressed")
	}
}

func TestMediaInfoVerb(t *testing.T) {
	keys := withFakeSendInput(t, ^uint32(0), nil)
	withFakeSession(t, &fakeSession{aumid: "vlc.exe", status: MediaPaused, title: "Movie"}, nil)
	if _, line, code := runMain(t, "media", "info"); code != 0 || line != `{"ok":true,"media":{"status":"paused","title":"Movie","app":"VLC"}}` {
		t.Errorf("exit %d, %s", code, line)
	}
	withFakeSession(t, nil, nil)
	if _, line, code := runMain(t, "media", "info"); code != 0 || line != `{"ok":true,"media":{"status":"none"}}` {
		t.Errorf("exit %d, %s", code, line)
	}
	if len(*keys) != 0 {
		t.Error("media info pressed a key")
	}
}

func TestPlaybackStatusName(t *testing.T) {
	want := map[int32]string{0: "none", 1: "stopped", 2: "stopped", 3: "stopped", 4: "playing", 5: "paused", 9: "none"}
	for in, w := range want {
		if got := playbackStatusName(in); got != w {
			t.Errorf("playbackStatusName(%d) = %s, want %s", in, got, w)
		}
	}
}
