package auth

import (
	"errors"
	"os"
	"syscall"
)

// A removed directory can remain delete-pending until Windows closes its last
// handle. Mkdir then reports access denied instead of already-exists. The normal
// lock deadline/cancellation bounds retries; ownership still requires Mkdir to
// succeed, and we never remove another process's lock.
func lockBusy(err error) bool {
	return os.IsExist(err) || errors.Is(err, syscall.ERROR_ACCESS_DENIED)
}
