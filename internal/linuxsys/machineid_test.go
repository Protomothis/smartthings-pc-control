package linuxsys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The vector is systemd's own: src/libsystemd/sd-id128/test-id128.c
// (TEST(sd_id128_get_app_specific)) checks
// sd_id128_get_app_specific(51df0b4b…73b8, f03daaeb…772e) == 1dee5954…8a86.
func TestAppSpecificIDMatchesSystemd(t *testing.T) {
	base, _ := ParseID128("51df0b4bc3b04c9780e299b98ca373b8")
	app, _ := ParseID128("f03daaeb1c334b43a732172944bf772e")
	if got, want := AppSpecificID(base, app).String(), "1dee5954-e75c-4d6f-b96c-c6c04ca18a86"; got != want {
		t.Fatalf("AppSpecificID = %s, want %s", got, want)
	}
}

func TestParseID128(t *testing.T) {
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{"51df0b4bc3b04c9780e299b98ca373b8\n", true},
		{"51df0b4b-c3b0-4c97-80e2-99b98ca373b8", true},
		{"", false},
		{"51df0b4bc3b04c9780e299b98ca373b", false},
		{"zzdf0b4bc3b04c9780e299b98ca373b8", false},
		{"uninitialized\n", false},
	} {
		if _, err := ParseID128(tc.in); (err == nil) != tc.ok {
			t.Errorf("ParseID128(%q) err = %v, want ok=%v", tc.in, err, tc.ok)
		}
	}
}

func TestAppIDIsValid(t *testing.T) {
	id, err := ParseID128(AppID)
	if err != nil || id.IsZero() {
		t.Fatalf("AppID %q: %v", AppID, err)
	}
}

// The reported id is derived, never the raw machine-id, and an empty or
// all-zero file (first boot, "uninitialized") is an error, not a shared id.
func TestMachineIDFrom(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(s), 0o600)
		return p
	}
	raw := "51df0b4bc3b04c9780e299b98ca373b8"
	id, err := machineIDFrom(write("ok", raw+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s := strings.ReplaceAll(id.String(), "-", ""); s == raw {
		t.Fatal("machine id exposed unchanged")
	}
	again, _ := machineIDFrom(write("ok2", raw))
	if again != id {
		t.Fatal("not stable")
	}
	for _, bad := range []string{"", "00000000000000000000000000000000\n", "uninitialized\n"} {
		if _, err := machineIDFrom(write("bad", bad)); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
	if _, err := machineIDFrom(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing file: want error")
	}
}
