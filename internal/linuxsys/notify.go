package linuxsys

import (
	"errors"
	"strings"
)

// notifyTarget validates $NOTIFY_SOCKET: an absolute path or an abstract
// socket name starting with '@' (Go turns the '@' into the leading NUL).
// "" means no supervisor is listening; vsock: targets are not supported.
func notifyTarget(env string) (string, error) {
	switch {
	case env == "":
		return "", nil
	case env[0] == '/' || (env[0] == '@' && len(env) > 1):
		return env, nil
	}
	return "", errors.New("sd_notify: unsupported NOTIFY_SOCKET")
}

// statusMessage builds STATUS=… with line breaks flattened, so a status
// text cannot smuggle in another assignment such as READY=1.
func statusMessage(s string) string {
	return "STATUS=" + strings.Join(strings.Fields(s), " ")
}
