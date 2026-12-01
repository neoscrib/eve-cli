//go:build !windows

package names

import "os"

func replaceCacheFile(old, target string) error { return os.Rename(old, target) }
