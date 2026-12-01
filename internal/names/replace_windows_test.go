package names

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCacheReplacementWaitsForWindowsReader(t *testing.T) {
	c := Cache{Directory: t.TempDir()}
	entry := Entry{Key: Key{"inventory_type", "34"}, Name: "Old name", Category: "inventory_type", FetchedAt: time.Now()}
	if err := c.Put(entry); err != nil {
		t.Fatal(err)
	}
	path, _ := c.path(entry.Key)
	reader, err := os.Open(path) // Go's Windows file handles do not share DELETE.
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	defer func() { reader.Close(); wg.Wait() }()
	done := make(chan error, 1)
	wg.Go(func() {
		entry.Name = "New name"
		done <- c.Put(entry)
	})
	select {
	case err := <-done:
		t.Fatal("replacement did not wait for the open reader", err)
	case <-time.After(50 * time.Millisecond):
	}
	reader.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := c.Get(entry.Key)
	if err != nil || got.Name != "New name" {
		t.Fatal("replacement was incomplete", got, err)
	}
	temps, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".name-*"))
	if err != nil || len(temps) != 0 {
		t.Fatal("temporary files leaked", temps, err)
	}
}

func TestCacheReplacementTimeoutPreservesWindowsEntry(t *testing.T) {
	c := Cache{Directory: t.TempDir()}
	entry := Entry{Key: Key{"inventory_type", "34"}, Name: "Old name", Category: "inventory_type", FetchedAt: time.Now()}
	if err := c.Put(entry); err != nil {
		t.Fatal(err)
	}
	path, _ := c.path(entry.Key)
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	entry.Name = "New name"
	if err := c.Put(entry); err == nil {
		t.Fatal("replacement succeeded while a reader held the target")
	}
	reader.Close()
	got, err := c.Get(entry.Key)
	if err != nil || got.Name != "Old name" {
		t.Fatal("failed replacement damaged the previous entry", got, err)
	}
	temps, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".name-*"))
	if err != nil || len(temps) != 0 {
		t.Fatal("temporary files leaked after failure", temps, err)
	}
}
