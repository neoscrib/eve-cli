package names

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Windows can briefly refuse replacement when another process has the target
// open or a concurrent rename is finishing. Keep the complete temporary file
// and retry only these errors, without deleting or truncating the old entry.
func replaceCacheFile(old, target string) error {
	const sharingViolation syscall.Errno = 32 // ERROR_SHARING_VIOLATION
	until := time.Now().Add(2 * time.Second)
	delay := 5 * time.Millisecond
	for {
		err := os.Rename(old, target)
		if err == nil || !(errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, sharingViolation)) {
			return err
		}
		if time.Now().Add(delay).After(until) {
			return err
		}
		time.Sleep(delay)
		delay = min(delay*2, 100*time.Millisecond)
	}
}
