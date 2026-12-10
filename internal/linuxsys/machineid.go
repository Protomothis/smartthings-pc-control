package linuxsys

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

// AppID is this program's 128-bit application id. The machine id the
// client reports is derived from /etc/machine-id with it, so the raw
// machine id (which systemd asks applications not to expose) never leaves
// the host. Changing it changes every Linux client's machine id and makes
// the driver see a new device: never change it.
const AppID = "d3e9ddf768c84aff8798c9388291c4c5"

// ID128 is a 128-bit id such as /etc/machine-id.
type ID128 [16]byte

// ParseID128 reads a 128-bit id written as 32 hex digits, the form of
// /etc/machine-id; the dashed UUID form is accepted too. Surrounding
// whitespace is ignored.
func ParseID128(s string) (ID128, error) {
	var id ID128
	h := strings.ReplaceAll(strings.TrimSpace(s), "-", "")
	if len(h) != 32 {
		return id, fmt.Errorf("id128: want 32 hex digits, got %d", len(h))
	}
	if _, err := hex.Decode(id[:], []byte(h)); err != nil {
		return id, fmt.Errorf("id128: %w", err)
	}
	return id, nil
}

// String formats the id as a lowercase UUID (8-4-4-4-12), the same shape
// as the Windows client's MachineGuid.
func (id ID128) String() string {
	h := hex.EncodeToString(id[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// IsZero reports whether every byte is zero.
func (id ID128) IsZero() bool { return id == ID128{} }

// AppSpecificID derives an application-specific id from base the way
// systemd's sd_id128_get_app_specific() does: HMAC-SHA256 keyed with the
// 16 bytes of base over the 16 bytes of app, keep the first 16 bytes and
// set the UUID version 4 and DCE variant bits.
func AppSpecificID(base, app ID128) ID128 {
	m := hmac.New(sha256.New, base[:])
	m.Write(app[:])
	var id ID128
	copy(id[:], m.Sum(nil))
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return id
}

var errNoMachineID = errors.New("machine id is empty or all zeros")

// machineIDFrom reads a machine-id file and returns this program's
// app-specific id for it.
func machineIDFrom(path string) (ID128, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return ID128{}, err
	}
	base, err := ParseID128(string(b))
	if err != nil {
		return ID128{}, fmt.Errorf("%s: %w", path, err)
	}
	if base.IsZero() {
		return ID128{}, fmt.Errorf("%s: %w", path, errNoMachineID)
	}
	app, err := ParseID128(AppID)
	if err != nil {
		panic(err) // a constant
	}
	return AppSpecificID(base, app), nil
}
