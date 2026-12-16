// Package media holds shared media validation and helpers used by both the
// sticker and downloader features, so logic is not duplicated across them.
package media

import (
	"errors"
	"fmt"
)

// Validate checks that data is non-empty and within maxBytes (when maxBytes > 0).
func Validate(data []byte, maxBytes int) error {
	if len(data) == 0 {
		return errors.New("media attachment is empty")
	}
	if maxBytes > 0 && len(data) > maxBytes {
		return fmt.Errorf("input exceeds %d MiB", maxBytes>>20)
	}
	return nil
}
