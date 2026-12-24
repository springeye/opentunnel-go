//go:build unix

// unix half of the self-restart: replace the process image in place.
package main

import "syscall"

func execSelf(exe string, args, env []string) error {
	return syscall.Exec(exe, args, env)
}
