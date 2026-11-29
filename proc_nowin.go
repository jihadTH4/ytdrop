//go:build !windows

package main

import "os/exec"

// hidden: only Windows needs to hide the console window of helper programs.
func hidden(cmd *exec.Cmd) *exec.Cmd { return cmd }

// killTree stops a helper program.
func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
