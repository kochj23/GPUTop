package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kochj23/GPUTop/internal/server"
)

// stripSudo removes the --sudo flag (in any spelling the flag package
// accepts) so the re-run does not try to elevate again.
func stripSudo(args []string) []string {
	out := make([]string, 0, len(args))
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...)
		}
		if name, isFlag := strings.CutPrefix(a, "-"); isFlag {
			name = strings.TrimPrefix(name, "-")
			if name == "sudo" || name == "sudo=true" {
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

// selfPath is the absolute, symlink-free path of the running binary: sudo
// must be handed exactly the file that is running, not whatever a relative
// name or a link might resolve to a moment later.
func selfPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	return filepath.Abs(exe)
}

// sudoArgv builds the argument vector for sudo. No shell is involved: every
// argument is passed as its own element, and "--" stops sudo from reading
// any of ours as its own option.
func sudoArgv(exe string, args []string) []string {
	return append([]string{"sudo", "--", exe}, args...)
}

// checkServeSudo refuses to start a root daemon on a network address.
func checkServeSudo(sudo bool, addr string) error {
	if sudo && !server.IsLoopback(addr) {
		return fmt.Errorf("refusing --sudo with --addr %s: a daemon running as root should not listen on the network. "+
			"Use a loopback address with --sudo, or start gputop as root yourself if that is really what you want", addr)
	}
	return nil
}
