package activity

import (
	"strings"
	"testing"
)

func TestToolhelpProcessNamesSeesThisProcess(t *testing.T) {
	names, err := ToolhelpNames()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) < 2 {
		t.Fatalf("only %d processes listed", len(names))
	}
	// The test binary itself is running, whatever its name.
	found := false
	for _, n := range names {
		if strings.HasSuffix(strings.ToLower(n), ".test.exe") || strings.HasSuffix(strings.ToLower(n), "service.test.exe") {
			found = true
		}
	}
	if !found {
		t.Errorf("the test binary is not in the list (%d names)", len(names))
	}
}
