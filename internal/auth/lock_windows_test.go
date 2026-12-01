package auth

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestLockWaitsForWindowsPendingDirectoryDeletion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".auth-lock")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := syscall.CreateFile(p, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	closeHandle := func() { once.Do(func() { syscall.CloseHandle(handle) }) }
	defer closeHandle()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// The directory no longer accepts a new Mkdir until its reader releases it.
	if err := os.Mkdir(path, 0700); !lockBusy(err) {
		t.Fatal("fixture did not create a delete-pending lock directory", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		unlock, err := lock(ctx, dir)
		if err == nil {
			unlock()
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatal("lock did not wait for directory deletion", err)
	case <-time.After(50 * time.Millisecond):
	}
	closeHandle()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
