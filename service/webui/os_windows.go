package webui

import (
	"time"

	"golang.org/x/sys/windows"
)

// Token is a user's primary token (WTSQueryUserToken), Deps.UserToken's
// answer.
type Token = windows.Token

// sinceBoot is the PC's uptime.
func sinceBoot() time.Duration { return windows.DurationSinceBoot() }

// targetUserSID is the SID of the user the presets run as (the target
// session's), "" when nobody is logged in.
func (s *Server) targetUserSID() string {
	id, err := s.d.Heartbeat.Target()
	if err != nil {
		return ""
	}
	tok, err := s.d.UserToken(id)
	if err != nil {
		return ""
	}
	defer tok.Close()
	u, err := tok.GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}
