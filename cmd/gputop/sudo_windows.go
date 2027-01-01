package main

import "errors"

// elevate cannot re-run through sudo on Windows; say what to do instead.
func elevate([]string) error {
	return errors.New("--sudo is not available on Windows. Open an elevated terminal " +
		"(right-click Windows Terminal or PowerShell, \"Run as administrator\") and run gputop there")
}
