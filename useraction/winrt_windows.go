package useraction

// A minimal WinRT binding for the system media session (#117): just enough
// of Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager
// to find the current session, read what it plays and send it play, pause,
// stop, next and previous. Like coreaudio.go it calls the vtables directly
// with syscall.SyscallN; no WinRT projection library is involved.
//
// WinRT objects are COM objects whose interfaces derive from IInspectable
// (IUnknown plus GetIids, GetRuntimeClassName and GetTrustLevel), so an
// interface's own methods start at vtable slot 6. A runtime class travels
// in the ABI as its default interface, which is why the pointers GetResults
// and GetCurrentSession hand back can be called without a QueryInterface.
// The slot numbers below follow the method order of Windows.Media.winmd.
//
// Asynchronous methods return an IAsyncOperation<T>. Instead of a
// completion delegate — which would mean implementing a COM object in Go —
// await polls the operation's IAsyncInfo.Status with a bounded wait; the
// operations used here finish in a few milliseconds.
//
// Every call happens on the media thread (mediathread.go), which stays in
// the MTA for good (enterMTA; that is all RoInitialize(RO_INIT_MULTITHREADED)
// would set up). The session manager lives there as long as the process:
// Windows never lets go of the event subscription behind a manager, not
// even after its last Release, so requesting one per read leaked one per
// read (#200).
//
// A kept manager does not ask the service (NPSMSvc) for the current session
// or its status. Both come from memory that the service's events keep
// up to date; only the track and the controls are calls to it. That makes
// a read cheaper, and it means a manager whose service was restarted would
// go on answering from the past, without an error. gsmtcManager therefore
// watches the service's process.

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modCombase                    = windows.NewLazySystemDLL("combase.dll")
	procRoGetActivationFactory    = modCombase.NewProc("RoGetActivationFactory")
	procWindowsCreateString       = modCombase.NewProc("WindowsCreateString")
	procWindowsDeleteString       = modCombase.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuffer = modCombase.NewProc("WindowsGetStringRawBuffer")
)

const gsmtcManagerClass = "Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager"

var (
	// IGlobalSystemMediaTransportControlsSessionManagerStatics
	iidGSMTCManagerStatics = windows.GUID{Data1: 0x2050C4EE, Data2: 0x11A0, Data3: 0x57DE, Data4: [8]byte{0xAE, 0xD7, 0xC9, 0x7C, 0x70, 0x33, 0x82, 0x45}}
	// IAsyncInfo
	iidIAsyncInfo = windows.GUID{Data1: 0x00000036, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

// Vtable slots. IUnknown is 0..2, IInspectable 3..5.
const (
	slotQueryInterface = 0

	// IGlobalSystemMediaTransportControlsSessionManagerStatics
	slotRequestAsync = 6
	// IAsyncInfo
	slotAsyncGetStatus    = 7
	slotAsyncGetErrorCode = 8
	slotAsyncCancel       = 9
	// IAsyncOperation<T>: put_Completed, get_Completed, GetResults
	slotAsyncGetResults = 8
	// IGlobalSystemMediaTransportControlsSessionManager
	slotGetCurrentSession = 6
	// IGlobalSystemMediaTransportControlsSession
	slotGetSourceAppUserModelID    = 6
	slotTryGetMediaPropertiesAsync = 7
	slotGetPlaybackInfo            = 9
	slotTryPlayAsync               = 10
	slotTryPauseAsync              = 11
	slotTryStopAsync               = 12
	slotTrySkipNextAsync           = 16
	slotTrySkipPreviousAsync       = 17
	slotTryTogglePlayPauseAsync    = 20
	// IGlobalSystemMediaTransportControlsSessionMediaProperties
	slotGetTitle      = 6
	slotGetArtist     = 9
	slotGetAlbumTitle = 10
	// IGlobalSystemMediaTransportControlsSessionPlaybackInfo
	slotGetPlaybackStatus = 7
)

// sessionControlSlot is the Try…Async method of each media verb.
var sessionControlSlot = map[string]int{
	"play":      slotTryPlayAsync,
	"pause":     slotTryPauseAsync,
	"playpause": slotTryTogglePlayPauseAsync,
	"stop":      slotTryStopAsync,
	"next":      slotTrySkipNextAsync,
	"prev":      slotTrySkipPreviousAsync,
}

// AsyncStatus values of IAsyncInfo.Status.
const (
	asyncStarted   = 0
	asyncCompleted = 1
	asyncCanceled  = 2
	asyncError     = 3
)

// GlobalSystemMediaTransportControlsSessionPlaybackStatus.
const (
	gsmtcClosed   = 0
	gsmtcOpened   = 1
	gsmtcChanging = 2
	gsmtcStopped  = 3
	gsmtcPlaying  = 4
	gsmtcPaused   = 5
)

// HRESULTs that mean "this Windows has no such API" rather than a failure.
const (
	regdbEClassNotReg = 0x80040154 // REGDB_E_CLASSNOTREG
	eNoInterface      = 0x80004002 // E_NOINTERFACE
)

// HRESULTs of a call whose server went away while it ran, so nobody knows
// whether it was carried out.
const (
	rpcCallFailed = 0x800706BE // RPC_S_CALL_FAILED
	rpcServerDied = 0x80010007 // RPC_E_SERVER_DIED
)

// serverGoneCodes are the HRESULTs that mean the other side of a COM
// object is no longer there (errServerGone).
var serverGoneCodes = map[uint32]bool{
	rpcCallFailed: true,
	rpcServerDied: true,
	0x800706BA:    true, // RPC_S_SERVER_UNAVAILABLE
	0x800706BF:    true, // RPC_S_CALL_FAILED_DNE
	0x800706B5:    true, // RPC_S_UNKNOWN_IF: the process is there, the service in it is not
	0x80010012:    true, // RPC_E_SERVER_DIED_DNE
	0x80010108:    true, // RPC_E_DISCONNECTED
	0x800401FD:    true, // CO_E_OBJNOTCONNECTED
}

const (
	// asyncPoll is how often await looks at an operation.
	asyncPoll = 5 * time.Millisecond
	// unwatchedManagerLife is how long a manager is kept when the service's
	// process could not be opened to watch it.
	unwatchedManagerLife = 6 * time.Hour
)

// errNoResult marks an operation that was started and whose outcome never
// became known: it took too long, was cancelled, or stopped answering.
var errNoResult = errors.New("no result")

// hstring is an HSTRING handle; 0 is the empty string.
type hstring uintptr

func newHString(s string) (hstring, error) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h hstring
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	if err := check("WindowsCreateString", uint32(hr)); err != nil {
		return 0, err
	}
	return h, nil
}

// String copies the characters out; the handle stays owned by the caller.
func (h hstring) String() string {
	if h == 0 {
		return ""
	}
	var n uint32
	p, _, _ := procWindowsGetStringRawBuffer.Call(uintptr(h), uintptr(unsafe.Pointer(&n)))
	if p == 0 || n == 0 {
		return ""
	}
	// Reinterpret the returned address as a pointer without a
	// uintptr→unsafe.Pointer conversion (which vet rightly distrusts).
	buf := *(**uint16)(unsafe.Pointer(&p))
	return windows.UTF16ToString(unsafe.Slice(buf, n))
}

func (h hstring) free() {
	if h != 0 {
		procWindowsDeleteString.Call(uintptr(h))
	}
}

// getString calls a property getter that returns an HSTRING.
func getString(o *comObject, slot int, op string) (string, error) {
	var h hstring
	if err := check(op, o.call(slot, uintptr(unsafe.Pointer(&h)))); err != nil {
		return "", err
	}
	defer h.free()
	return h.String(), nil
}

// await waits for an IAsyncOperation to finish, at most timeout. A
// timed-out operation is cancelled. An error that is not errNoResult is the
// operation's own answer.
func await(op *comObject, name string, timeout time.Duration) error {
	var info *comObject
	if err := check(name+": QueryInterface(IAsyncInfo)",
		op.call(slotQueryInterface, uintptr(unsafe.Pointer(&iidIAsyncInfo)), uintptr(unsafe.Pointer(&info)))); err != nil {
		return fmt.Errorf("%w: %w", errNoResult, err)
	}
	defer info.release()
	deadline := time.Now().Add(timeout)
	for {
		var status int32
		if err := check(name+": IAsyncInfo.Status", info.call(slotAsyncGetStatus, uintptr(unsafe.Pointer(&status)))); err != nil {
			return fmt.Errorf("%w: %w", errNoResult, err)
		}
		switch status {
		case asyncCompleted:
			return nil
		case asyncCanceled:
			return fmt.Errorf("%s: %w: cancelled", name, errNoResult)
		case asyncError:
			var hr int32
			info.call(slotAsyncGetErrorCode, uintptr(unsafe.Pointer(&hr)))
			return &hresultError{op: name, hr: uint32(hr)}
		}
		if time.Now().After(deadline) {
			info.call(slotAsyncCancel)
			return fmt.Errorf("%s: %w within %v", name, errNoResult, timeout)
		}
		time.Sleep(asyncPoll)
	}
}

// awaitObject runs an async method that yields an object and returns it.
func awaitObject(o *comObject, slot int, name string, timeout time.Duration) (*comObject, error) {
	var op *comObject
	if err := check(name, o.call(slot, uintptr(unsafe.Pointer(&op)))); err != nil {
		return nil, err
	}
	defer op.release()
	if err := await(op, name, timeout); err != nil {
		return nil, err
	}
	var result *comObject
	if err := check(name+": GetResults", op.call(slotAsyncGetResults, uintptr(unsafe.Pointer(&result)))); err != nil {
		return nil, err
	}
	return result, nil
}

// awaitBool runs an async method that yields a boolean.
func awaitBool(o *comObject, slot int, name string, timeout time.Duration) (bool, error) {
	var op *comObject
	if err := check(name, o.call(slot, uintptr(unsafe.Pointer(&op)))); err != nil {
		return false, err
	}
	defer op.release()
	if err := await(op, name, timeout); err != nil {
		return false, err
	}
	var ok uint8 // WinRT boolean is one byte
	if err := check(name+": GetResults", op.call(slotAsyncGetResults, uintptr(unsafe.Pointer(&ok)))); err != nil {
		return false, fmt.Errorf("%w: %w", errNoResult, err)
	}
	return ok != 0, nil
}

// enterMTA puts the calling thread into the multithreaded apartment for the
// rest of its life. Unlike withCOM it does not accept a thread that already
// is in a single-threaded one: nothing would pump its messages, and the
// manager's events come in for as long as it lives.
func enterMTA() error {
	err := windows.CoInitializeEx(0, coinitMTA)
	var errno syscall.Errno
	if err == nil || errors.As(err, &errno) && uint32(errno) == sFalse {
		return nil
	}
	return fmt.Errorf("CoInitializeEx: %w", err)
}

// gsmtcManager is the session manager. It implements sessionManager.
type gsmtcManager struct {
	obj *comObject // IGlobalSystemMediaTransportControlsSessionManager
	// services are the processes to watch, usually one; none when they
	// could not be opened.
	services []windows.Handle
	made     time.Time
}

// newSessionManager requests a session manager. See mediathread.go for why
// this must stay rare.
func newSessionManager() (sessionManager, error) {
	if err := procRoGetActivationFactory.Find(); err != nil {
		return nil, errNoMediaSessionAPI
	}
	class, err := newHString(gsmtcManagerClass)
	if err != nil {
		return nil, err
	}
	defer class.free()
	var statics *comObject
	hr, _, _ := procRoGetActivationFactory.Call(uintptr(class), uintptr(unsafe.Pointer(&iidGSMTCManagerStatics)), uintptr(unsafe.Pointer(&statics)))
	if uint32(hr) == regdbEClassNotReg || uint32(hr) == eNoInterface {
		return nil, errNoMediaSessionAPI
	}
	if err := check("RoGetActivationFactory(SessionManager)", uint32(hr)); err != nil {
		return nil, err
	}
	defer statics.release()

	mgr, err := awaitObject(statics, slotRequestAsync, "SessionManager.RequestAsync", sessionManagerTimeout)
	if err != nil {
		return nil, err
	}
	// Look for the service only now that it has answered the request.
	return &gsmtcManager{obj: mgr, services: openMediaServices(), made: time.Now()}, nil
}

func (m *gsmtcManager) CurrentSession() (mediaSession, error) {
	var sess *comObject
	if err := check("GetCurrentSession", m.obj.call(slotGetCurrentSession, uintptr(unsafe.Pointer(&sess)))); err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, nil
	}
	// Best effort: a session without an id still has a status and controls.
	aumid, _ := getString(sess, slotGetSourceAppUserModelID, "SourceAppUserModelId")
	return &gsmtcSession{obj: sess, aumid: aumid}, nil
}

// Gone reports that the service this manager gets its events from has
// ended. Without a process to watch, the manager is only trusted for a
// while.
func (m *gsmtcManager) Gone() bool {
	if len(m.services) == 0 {
		return time.Since(m.made) >= unwatchedManagerLife
	}
	for _, h := range m.services {
		if ev, _ := windows.WaitForSingleObject(h, 0); ev == windows.WAIT_OBJECT_0 {
			return true
		}
	}
	return false
}

func (m *gsmtcManager) Close() {
	m.obj.release()
	m.obj = nil
	for _, h := range m.services {
		windows.CloseHandle(h)
	}
	m.services = nil
}

// mediaServicePrefix starts the names of the service's per-user instances
// ("NPSMSvc_a7016").
const mediaServicePrefix = "NPSMSvc_"

// openMediaServices opens the processes of the running media session
// services. There is one per logged-in user and nothing in it names whose
// it is, but an ordinary process can only open its own user's.
func openMediaServices() []windows.Handle {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseServiceHandle(scm) }()
	var need, n uint32
	const types = windows.SERVICE_WIN32 | serviceUserInstance
	// The first call only asks for the size; leave some room for services
	// that start in between.
	_ = windows.EnumServicesStatusEx(scm, windows.SC_ENUM_PROCESS_INFO, types, windows.SERVICE_ACTIVE, nil, 0, &need, &n, nil, nil)
	// uint64s, so the records are aligned.
	buf := make([]uint64, need/8+512)
	if err := windows.EnumServicesStatusEx(scm, windows.SC_ENUM_PROCESS_INFO, types, windows.SERVICE_ACTIVE,
		(*byte)(unsafe.Pointer(&buf[0])), uint32(len(buf)*8), &need, &n, nil, nil); err != nil {
		return nil
	}
	var out []windows.Handle
	for _, s := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), n) {
		if !strings.HasPrefix(windows.UTF16PtrToString(s.ServiceName), mediaServicePrefix) {
			continue
		}
		if h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, s.ServiceStatusProcess.ProcessId); err == nil {
			out = append(out, h)
		}
	}
	return out
}

// serviceUserInstance is SERVICE_USER_SERVICE|SERVICE_USERSERVICE_INSTANCE:
// a per-user service's running copy.
const serviceUserInstance = 0x40 | 0x80

// gsmtcSession is the current session. It implements mediaSession; use and
// close it within the call that got it.
type gsmtcSession struct {
	obj   *comObject // IGlobalSystemMediaTransportControlsSession
	aumid string
}

func (s *gsmtcSession) AppID() string { return s.aumid }

func (s *gsmtcSession) Status() (string, error) {
	var info *comObject
	if err := check("GetPlaybackInfo", s.obj.call(slotGetPlaybackInfo, uintptr(unsafe.Pointer(&info)))); err != nil {
		return "", err
	}
	defer info.release()
	var st int32
	if err := check("PlaybackStatus", info.call(slotGetPlaybackStatus, uintptr(unsafe.Pointer(&st)))); err != nil {
		return "", err
	}
	return playbackStatusName(st), nil
}

// playbackStatusName maps the WinRT enum to the wire values. A session
// that is open but not playing (Opened, and Changing between tracks) reads
// as stopped; Closed is a session on its way out, so nothing plays.
func playbackStatusName(st int32) string {
	switch st {
	case gsmtcPlaying:
		return MediaPlaying
	case gsmtcPaused:
		return MediaPaused
	case gsmtcStopped, gsmtcOpened, gsmtcChanging:
		return MediaStopped
	}
	return MediaNone
}

func (s *gsmtcSession) Properties() (title, artist, album string, err error) {
	props, err := awaitObject(s.obj, slotTryGetMediaPropertiesAsync, "TryGetMediaPropertiesAsync", sessionCallTimeout)
	if err != nil {
		return "", "", "", err
	}
	defer props.release()
	if title, err = getString(props, slotGetTitle, "Title"); err != nil {
		return "", "", "", err
	}
	artist, _ = getString(props, slotGetArtist, "Artist")
	album, _ = getString(props, slotGetAlbumTitle, "AlbumTitle")
	return title, artist, album, nil
}

// mayHaveRun reports whether the request behind err can have reached the app
// all the same, as opposed to one that was never sent or that failed.
func mayHaveRun(err error) bool {
	var he *hresultError
	return errors.Is(err, errNoResult) ||
		errors.As(err, &he) && (he.hr == rpcCallFailed || he.hr == rpcServerDied)
}

func (s *gsmtcSession) Control(verb string) (bool, error) {
	slot, ok := sessionControlSlot[verb]
	if !ok {
		return false, nil
	}
	done, err := awaitBool(s.obj, slot, "Session."+verb, sessionCallTimeout)
	if err != nil && mayHaveRun(err) {
		err = fmt.Errorf("%w: %w", err, errVerbUnknown)
	}
	return done, err
}

func (s *gsmtcSession) Close() {
	s.obj.release()
	s.obj = nil
}
