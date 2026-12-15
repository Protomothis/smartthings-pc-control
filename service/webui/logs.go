package webui

// GET /api/logs: the desktop app's log tab and the page's log card (#193).

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/httpx"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
)

// logLines is how many lines GET /api/logs returns at most.
const logLines = 100

// logReadTimeout bounds one Deps.Logs read (a journalctl run on Linux).
const logReadTimeout = 5 * time.Second

// serveLogs serves GET /api/logs: {"lines": [...], "source": "file" |
// "journal"}, plus "error" when the log cannot be read — lines is then []
// and the page says why rather than showing an empty box.
func (s *Server) serveLogs(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"lines": []string{}}
	if s.d.Logs != nil {
		out["source"] = "journal"
		ctx, cancel := context.WithTimeout(r.Context(), logReadTimeout)
		defer cancel()
		if lines, err := s.d.Logs(ctx, logLines); err != nil {
			out["error"] = err.Error()
		} else if lines != nil {
			out["lines"] = lines
		}
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	out["source"] = "file"
	logPath := logx.Path()
	if logPath == "" {
		out["error"] = "log path unknown"
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		out["error"] = err.Error()
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > logLines {
		lines = lines[len(lines)-logLines:]
	}
	out["lines"] = lines
	httpx.WriteJSON(w, http.StatusOK, out)
}
