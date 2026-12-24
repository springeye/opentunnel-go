//go:build !unix

// non-unix half of the self-restart (development only): spawn a child
// with inherited stdio and exit; unix containers use execSelf.
package main

import (
	"os"
	"os/exec"
)

func execSelf(exe string, args, env []string) error {
	child := exec.Command(args[0], args[1:]...)
	child.Env = env
	child.Stdin = os.Stdin
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
