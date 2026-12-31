//go:build !windows

package ui

import "os"

// enableVT is a no-op off Windows: terminals interpret ANSI escapes natively.
func enableVT(*os.File) (restore func()) { return func() {} }
