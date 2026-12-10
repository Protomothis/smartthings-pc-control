package power

import (
	"errors"
	"fmt"
)

// ReadCapabilities is not implemented on Linux yet (#185): the Linux
// client asks logind (CanSuspend, CanHibernate) instead.
func ReadCapabilities() (Capabilities, error) {
	return Capabilities{}, fmt.Errorf("power capabilities: %w", errors.ErrUnsupported)
}
