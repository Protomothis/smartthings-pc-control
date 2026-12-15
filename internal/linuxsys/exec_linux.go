package linuxsys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ExecRunner is the real Runner: it starts a known tool by absolute path
// with a fixed C locale (so output is parseable) and returns its standard
// output. A non-zero exit returns the output together with an error that
// carries the first line of standard error.
func ExecRunner(ctx context.Context, argv ...string) ([]byte, error) {
	if len(argv) == 0 {
		return nil, errors.New("linuxsys: empty command")
	}
	path, err := toolPath(argv[0], fileExists)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, argv[1:]...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n"); line != "" {
			err = fmt.Errorf("%w: %s", err, truncate(line))
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// NewPower returns a Power that runs the real tools.
func NewPower() *Power { return &Power{Run: ExecRunner} }
