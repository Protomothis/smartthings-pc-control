package activity

import (
	"errors"
	"fmt"
)

// ToolhelpNames has no process list on Linux (#185): app detection is a
// desktop feature the headless client does not offer.
func ToolhelpNames() ([]string, error) {
	return nil, fmt.Errorf("process list: %w", errors.ErrUnsupported)
}
