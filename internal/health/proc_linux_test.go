package health

import (
	"testing"
	"time"
)

func TestParseStat(t *testing.T) {
	// The command name holds a space and a ')' of its own.
	line := "4242 (smart) pc) S 1 4242 4242 0 -1 4194560 100 0 0 0 250 50 0 0 20 0 9 0 12345 1000000 500 18446744073709551615"
	u, s, start, err := parseStat(line)
	if err != nil || u != 250 || s != 50 || start != 12345 {
		t.Errorf("parseStat = %d %d %d %v", u, s, start, err)
	}
	if _, _, _, err := parseStat("4242 smart S 1"); err == nil {
		t.Error("a line without the name's ')' parsed")
	}
}

func TestParseBootTime(t *testing.T) {
	got, err := parseBootTime("cpu  1 2 3\nbtime 1765000000\nprocesses 9\n")
	if err != nil || !got.Equal(time.Unix(1765000000, 0)) {
		t.Errorf("parseBootTime = %v, %v", got, err)
	}
	if _, err := parseBootTime("cpu 1\n"); err == nil {
		t.Error("no btime parsed")
	}
}

func TestParseStatusMemory(t *testing.T) {
	rss, anon := parseStatusMemory("Name:\tsmartthings\nVmRSS:\t   20480 kB\nRssAnon:\t   8192 kB\nThreads:\t9\n")
	if rss != 20480*1024 || anon != 8192*1024 {
		t.Errorf("rss %d anon %d", rss, anon)
	}
}
