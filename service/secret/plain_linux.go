package secret

import "errors"

// Linux has no DPAPI (#185). config.json there is 0600 and owned by the
// daemon's user (internal/secureacl), which is the protection the design
// asks for, so the token is stored as written.

// Protect returns plain unchanged on Linux: the file's mode protects it.
func Protect(plain string) (string, error) {
	return plain, nil
}

// Unprotect returns a plaintext value unchanged. A "dpapi:" value comes
// from a Windows config.json and cannot be decrypted here; the error never
// contains the stored value.
func Unprotect(stored string) (string, error) {
	if !IsProtected(stored) {
		return stored, nil
	}
	return "", errors.New("secret: a DPAPI value cannot be decrypted on Linux")
}
