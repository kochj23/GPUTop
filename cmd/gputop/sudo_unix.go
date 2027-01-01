//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// elevate replaces this process with `sudo -- <self> <args>`. sudo inherits
// the terminal, so it does any prompting itself: gputop never sees a
// password. The environment is passed on untouched for sudo's own policy
// (env_reset, secure_path) to filter. Returns only on failure.
func elevate(args []string) error {
	sudo, err := exec.LookPath("sudo")
	if err != nil {
		return fmt.Errorf("--sudo needs sudo, which is not on PATH; run gputop as root instead")
	}
	exe, err := selfPath()
	if err != nil {
		return fmt.Errorf("cannot find the gputop binary to re-run: %w", err)
	}
	argv := sudoArgv(exe, args)
	fmt.Fprintf(os.Stderr, "gputop: re-running as root: %q\n", argv)
	return fmt.Errorf("sudo: %w", syscall.Exec(sudo, argv, os.Environ()))
}
