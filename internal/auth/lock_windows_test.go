package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestLockWaitsForWindowsPendingDirectoryDeletion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".auth-lock")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	calls := 0
	unlock, err := lockWithMkdir(ctx, dir, func(name string, mode os.FileMode) error {
		calls++
		if calls <= 2 {
			// Reproduce the error observed on the Windows runner without
			// depending on its filesystem's directory-deletion semantics.
			return &os.PathError{Op: "mkdir", Path: name, Err: syscall.ERROR_ACCESS_DENIED}
		}
		return os.Mkdir(name, mode)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if calls != 3 {
		t.Fatal("transient access error was not retried", calls)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("lock ownership was not acquired", err)
	}
	unlock()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("lock was not released", err)
	}
}

func TestWindowsLockRetryCancellationAndPermanentErrors(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := lockWithMkdir(ctx, dir, func(name string, _ os.FileMode) error {
		return &os.PathError{Op: "mkdir", Path: name, Err: syscall.ERROR_ACCESS_DENIED}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("Windows access-error retry ignored cancellation", err)
	}
	calls := 0
	_, err = lockWithMkdir(context.Background(), dir, func(name string, _ os.FileMode) error {
		calls++
		return &os.PathError{Op: "mkdir", Path: name, Err: syscall.ERROR_PATH_NOT_FOUND}
	})
	if !errors.Is(err, syscall.ERROR_PATH_NOT_FOUND) || calls != 1 {
		t.Fatal("permanent filesystem error was retried", err, calls)
	}
}
