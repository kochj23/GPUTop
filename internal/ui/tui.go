package ui

import (
	"context"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/kochj23/GPUTop/internal/monitor"
)

const (
	// Terminals without a readable size (and the pty used in tests).
	fallbackWidth  = 80
	fallbackHeight = 24
	// SIGWINCH does not exist on Windows, so the size is polled everywhere.
	resizePoll = 250 * time.Millisecond
	// Longest burst of input decoded at once; a key sequence is a few bytes.
	inputBufferSize = 256

	enterScreen = "\x1b[?1049h\x1b[?25l" // alternate screen, hide cursor
	leaveScreen = "\x1b[?25h\x1b[?1049l" // show cursor, back to main screen
	cursorHome  = "\x1b[H"
	clearLine   = "\x1b[K"
	clearBelow  = "\x1b[J"
)

// RunOptions are the testing aids of the live display.
type RunOptions struct {
	Frames int    // exit after drawing this many frames; 0 runs until quit
	Keys   string // key script, one step per frame (see parseKeyScript)
}

// Run drives the live display until a quit key, ctx cancellation, the frame
// limit or the end of a key script. The terminal is put back the way it was
// on every exit path.
func Run(ctx context.Context, m *monitor.Monitor, in, out *os.File, o RunOptions) error {
	restoreVT := enableVT(out)
	defer restoreVT()

	input := make(chan []byte, 8)
	if fd := int(in.Fd()); term.IsTerminal(fd) {
		old, err := term.MakeRaw(fd)
		if err != nil {
			return err
		}
		defer term.Restore(fd, old)
		enableVTInput(in) // undone by term.Restore
		// This goroutine stays blocked in Read after Run returns; the
		// process is about to exit, so it is left to die with it.
		go func() {
			for {
				buf := make([]byte, inputBufferSize)
				n, err := in.Read(buf)
				if err != nil || n == 0 {
					return
				}
				input <- buf[:n]
			}
		}()
	}

	out.WriteString(enterScreen)
	defer out.WriteString(leaveScreen)

	var ui model
	script := parseKeyScript(o.Keys)
	width, height := size(out)
	have := false
	redraw := func() {
		if have {
			out.WriteString(frame(ui.view(width, height), width, height))
		} else {
			out.WriteString(frame([]string{"gputop: taking the first sample..."}, width, height))
		}
	}

	m.Prime(time.Now())
	redraw()
	sample := time.NewTicker(m.Interval())
	defer sample.Stop()
	resize := time.NewTicker(resizePoll)
	defer resize.Stop()

	drawn := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-sample.C:
			// Sampling continues while paused so the load averages stay
			// true; only the picture is frozen.
			ui.setSnapshot(m.Step(now))
			have = true
			// Frame 1 shows the initial state, frame n+1 the state after
			// script step n.
			if drawn > 0 && len(script) > 0 {
				for _, k := range script[0] {
					if ui.handleKey(k) {
						return nil
					}
				}
				script = script[1:]
			}
			width, height = size(out)
			redraw()
			drawn++
			if (o.Frames > 0 && drawn >= o.Frames) || (o.Frames == 0 && o.Keys != "" && len(script) == 0) {
				return nil
			}
		case <-resize.C:
			if w, h := size(out); w != width || h != height {
				width, height = w, h
				redraw()
			}
		case b := <-input:
			for _, k := range decodeKeys(b) {
				if ui.handleKey(k) {
					return nil
				}
			}
			redraw()
		}
	}
}

func size(out *os.File) (width, height int) {
	w, h, err := term.GetSize(int(out.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		return fallbackWidth, fallbackHeight
	}
	return w, h
}

// frame turns lines into one full-screen repaint. Lines are clipped to the
// terminal and never followed by a final newline, so nothing is drawn
// outside it and the screen never scrolls. Raw mode needs explicit carriage
// returns.
func frame(lines []string, width, height int) string {
	if len(lines) > height {
		lines = lines[:max(height, 0)]
	}
	var b strings.Builder
	b.WriteString(cursorHome)
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(clip(l, width))
		b.WriteString(clearLine)
	}
	b.WriteString(clearBelow)
	return b.String()
}
