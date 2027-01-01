//go:build !windows

package collect

import "os"

// Privileged reports whether the process runs as root.
func Privileged() bool { return os.Geteuid() == 0 }
