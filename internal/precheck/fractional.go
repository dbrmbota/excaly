package precheck

import (
	"errors"
	"fmt"
	"strings"
)

var smallestIntegerKey = "A" + strings.Repeat("0", 26)

// ValidateFractionalIndex validates a rocicorp/fractional-indexing base-62 order key.
func ValidateFractionalIndex(key string) error {
	if key == "" {
		return errors.New("empty order key")
	}
	intLen, ok := integerPartLen(key[0])
	if !ok {
		return fmt.Errorf("invalid order key head %q", key[0])
	}
	if len(key) < intLen {
		return fmt.Errorf("order key %q shorter than integer part length %d", key, intLen)
	}
	for i := 1; i < len(key); i++ {
		if !isBase62(key[i]) {
			return fmt.Errorf("order key %q contains non-base62 byte %q at index %d", key, key[i], i)
		}
	}
	if key == smallestIntegerKey {
		return errors.New("forbidden smallest integer order key")
	}
	if len(key) > intLen && key[len(key)-1] == '0' {
		return fmt.Errorf("order key %q has trailing zero in fractional part", key)
	}
	return nil
}

func integerPartLen(head byte) (int, bool) {
	switch {
	case head >= 'a' && head <= 'z':
		return int(head-'a') + 2, true
	case head >= 'A' && head <= 'Z':
		return int('Z'-head) + 2, true
	default:
		return 0, false
	}
}

func isBase62(b byte) bool {
	return (b >= '0' && b <= '9') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= 'a' && b <= 'z')
}
