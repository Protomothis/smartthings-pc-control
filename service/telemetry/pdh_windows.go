package telemetry

// A minimal PDH (Performance Data Helper) binding: one query, wildcard
// counters, formatted arrays. Wildcard instances are expanded again at
// every collect, so GPU-engine instances of processes started later show
// up without re-adding the counter.

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modPDH                           = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQueryW                = modPDH.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounterW        = modPDH.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData          = modPDH.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterArrayW = modPDH.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery                = modPDH.NewProc("PdhCloseQuery")
)

const (
	pdhFmtDouble   = 0x00000200
	pdhFmtNoCap100 = 0x00008000
	pdhMoreData    = 0x800007D2
	// PDH_CSTATUS_VALID_DATA and PDH_CSTATUS_NEW_DATA.
	pdhCStatusValid = 0
	pdhCStatusNew   = 1
)

type (
	pdhQuery   struct{ h uintptr }
	pdhCounter uintptr
)

// pdhItem is PDH_FMT_COUNTERVALUE_ITEM_W with a double value (64-bit
// layout: name pointer, CStatus, padding, the value union).
type pdhItem struct {
	name    *uint16
	cstatus uint32
	_       uint32
	value   float64
}

func pdhErr(op string, r uintptr) error {
	return fmt.Errorf("%s: PDH 0x%08X", op, uint32(r))
}

func openPDHQuery() (*pdhQuery, error) {
	if err := modPDH.Load(); err != nil {
		return nil, err
	}
	var h uintptr
	if r, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&h))); r != 0 {
		return nil, pdhErr("PdhOpenQuery", r)
	}
	return &pdhQuery{h: h}, nil
}

// add adds a counter by its English path, so it works on any UI language.
func (q *pdhQuery) add(path string) (pdhCounter, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var c uintptr
	if r, _, _ := procPdhAddEnglishCounterW.Call(q.h, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&c))); r != 0 {
		return 0, pdhErr("PdhAddEnglishCounter", r)
	}
	return pdhCounter(c), nil
}

func (q *pdhQuery) collect() error {
	if r, _, _ := procPdhCollectQueryData.Call(q.h); r != 0 {
		return pdhErr("PdhCollectQueryData", r)
	}
	return nil
}

var errNoValidData = errors.New("no valid counter data")

// values is every instance of c with valid data, by instance name; false
// when the call fails or no instance has data yet (a rate counter needs two
// collects).
func (q *pdhQuery) values(c pdhCounter) (map[string]float64, bool) {
	vals, err := q.array(c)
	return vals, err == nil
}

func (q *pdhQuery) array(c pdhCounter) (map[string]float64, error) {
	const format = pdhFmtDouble | pdhFmtNoCap100
	var size, count uint32
	r, _, _ := procPdhGetFormattedCounterArrayW.Call(uintptr(c), format, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
	if r != pdhMoreData {
		if r == 0 {
			return nil, errNoValidData // no instances at all
		}
		return nil, pdhErr("PdhGetFormattedCounterArray", r)
	}
	if size == 0 {
		return nil, errNoValidData
	}
	// []uint64 keeps the buffer 8-byte aligned for the items.
	buf := make([]uint64, (size+7)/8)
	r, _, _ = procPdhGetFormattedCounterArrayW.Call(uintptr(c), format, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buf[0])))
	if r != 0 {
		return nil, pdhErr("PdhGetFormattedCounterArray", r)
	}
	items := unsafe.Slice((*pdhItem)(unsafe.Pointer(&buf[0])), count)
	out := make(map[string]float64, count)
	for _, it := range items {
		if it.cstatus != pdhCStatusValid && it.cstatus != pdhCStatusNew {
			continue
		}
		// Several processes may share an instance name: add them up.
		out[windows.UTF16PtrToString(it.name)] += it.value
	}
	if len(out) == 0 {
		return nil, errNoValidData
	}
	return out, nil
}

func (q *pdhQuery) close() {
	procPdhCloseQuery.Call(q.h)
}
