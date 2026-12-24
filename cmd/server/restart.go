// Self-restart (M9): after the setup wizard writes the config file,
// the server re-executes itself so the new configuration takes effect
// without anyone touching a shell. Split by GOOS: on unix the process
// image is replaced in place (syscall.Exec), which keeps the
// container alive when the server is PID 1; elsewhere a child is
// spawned with inherited stdio and the parent exits.
package main

import "os"

// restartSelf re-executes this binary with the same arguments and
// environment.
func restartSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return execSelf(exe, os.Args, os.Environ())
}
