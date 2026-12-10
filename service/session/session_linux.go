package session

// QueryInfo has no session to read on Linux (#185): the headless client
// has no interactive user session, so it is always ErrNoUserSession.
func QueryInfo(uint32) (Info, error) {
	return Info{}, ErrNoUserSession
}
