package main

// The WebUI's log card on Linux (#193): the daemon logs to stderr and
// journald keeps it (main.go), so there is no file for /api/logs to read.
// The card reads the unit's journal instead, through journalctl with a
// fixed argument list and no shell.

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// errNoJournalLines is the answer when journalctl gave nothing: the unit
// has logged nothing yet, or the journal is not readable by the account
// the service runs as (the install.sh --user drop-in without the
// systemd-journal group).
var errNoJournalLines = errors.New("no journal lines could be read for " + serviceName + " (the journal may not be readable by the service's account; try journalctl -u " + serviceName + ")")

// journalArgs is the journalctl call for the newest lines of this unit.
// --quiet leaves out the informational lines; anything else starting with
// "-- " is dropped by journalLines as well.
func journalArgs(lines int) []string {
	return []string{"journalctl", "--unit", serviceName + ".service", "--lines", strconv.Itoa(lines),
		"--output", "short-iso", "--no-pager", "--quiet"}
}

// journalLines is the WebUI's Deps.Logs: the newest n lines, oldest first.
func (a *agent) journalLines(ctx context.Context, n int) ([]string, error) {
	out, err := a.plat.Journal(ctx, n)
	if err != nil {
		return nil, err
	}
	lines := splitJournal(out, n)
	if len(lines) == 0 {
		return nil, errNoJournalLines
	}
	return lines, nil
}

// splitJournal is journalctl's output as lines, without blank lines and
// the "-- …" markers, at most n (the newest).
func splitJournal(out []byte, n int) []string {
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) == "" || strings.HasPrefix(l, "-- ") {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
