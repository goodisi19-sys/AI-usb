//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProfileLockReopensExistingMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.lock")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	release, err := acquireProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := acquireProfile(path); err == nil {
		other()
		release()
		t.Fatal("a second launcher acquired the same profile")
	}
	release()
	release, err = acquireProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	release()
}
