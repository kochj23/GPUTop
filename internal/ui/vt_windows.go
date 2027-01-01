package ui

import (
	"os"

	"golang.org/x/sys/windows"
)

const codePageUTF8 = 65001

// enableVT turns on ANSI escape processing and UTF-8 output for a Windows
// console (Windows Terminal has both already; conhost needs asking) and
// returns a function that puts the previous settings back.
func enableVT(out *os.File) (restore func()) {
	handle := windows.Handle(out.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return func() {}
	}
	if err := windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		return func() {}
	}
	codePage, cpErr := windows.GetConsoleOutputCP()
	if cpErr == nil {
		windows.SetConsoleOutputCP(codePageUTF8)
	}
	return func() {
		if cpErr == nil {
			windows.SetConsoleOutputCP(codePage)
		}
		windows.SetConsoleMode(handle, mode)
	}
}

// enableVTInput asks the console to deliver arrow and function keys as the
// same escape sequences Unix terminals send. The caller restores the input
// mode (term.Restore does).
func enableVTInput(in *os.File) {
	handle := windows.Handle(in.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err == nil {
		windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_INPUT)
	}
}
