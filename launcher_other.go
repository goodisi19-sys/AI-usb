//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
)

func acquireProfile(path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	return func() { file.Close(); os.Remove(path) }, nil
}

func quietChild(*exec.Cmd) {}

func showError(err error) { fmt.Fprintln(os.Stderr, err) }
