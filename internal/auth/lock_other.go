//go:build !windows

package auth

import "os"

func lockBusy(err error) bool { return os.IsExist(err) }
