package main

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// extPrefix is the add-ons' tree (#186): only main.go may import it.
const extPrefix = "github.com/Protomothis/smartthings-pc-control/ext/"

// The core never depends on an add-on, on either OS: the service, the
// shared packages and the client (all but main.go, which registers them).
func TestCoreDoesNotImportExtensions(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool")
	}
	for _, goos := range []string{"linux", "windows"} {
		cmd := exec.Command(goBin, "list", "-e", "-deps", "./service/...", "./internal/...")
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
		// -e: the Windows service package does not build for linux; its
		// imports are still listed.
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list (%s): %v\n%s", goos, err, out)
		}
		for _, pkg := range strings.Fields(string(out)) {
			if strings.HasPrefix(pkg, extPrefix) {
				t.Errorf("GOOS=%s: the core depends on %s", goos, pkg)
			}
		}
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, f := range files {
		if f == "main.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); strings.HasPrefix(p, extPrefix) {
				t.Errorf("%s imports %s: only main.go registers add-ons", f, p)
			}
		}
	}
}
