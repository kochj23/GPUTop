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

	enterScreen = "\x1b[?1049h\x1b[?25l" // alternate screen, hide cursor
	leaveScreen = "\x1b[?25h\x1b[?1049l" // show cursor, back to main screen
	cursorHome  = "\x1b[H"
	clearLine   = "\x1b[K"
	clearBelow  = "\x1b[J"

	keyCtrlC = 3
	footer   = "q quit   p sort by GPU%   m sort by memory"
)

// Run drives the live display until q, Ctrl-C, ctx cancellation or, when
// frames > 0, until that many frames have been drawn. The terminal is put
// back the way it was on every exit path.
func Run(ctx context.Context, m *monitor.Monitor, in, out *os.File, frames int) error {
	restoreVT := enableVT(out)
	defer restoreVT()

	keys := make(chan byte, 8)
	if fd := int(in.Fd()); term.IsTerminal(fd) {
		old, err := term.MakeRaw(fd)
		if err != nil {
			return err
		}
		defer term.Restore(fd, old)
		// This goroutine stays blocked in Read after Run returns; the
		// process is about to exit, so it is left to die with it.
		go func() {
			buf := make([]byte, 1)
			for {
				if n, err := in.Read(buf); err != nil || n == 0 {
					return
				}
				keys <- buf[0]
			}
		}()
	}

	out.WriteString(enterScreen)
	defer out.WriteString(leaveScreen)

	opts := Options{Color: true}
	width, height := size(out)
	var snap monitor.Snapshot
	have := false
	redraw := func() {
		opts.Width = width
		if have {
			out.WriteString(frame(Render(snap, opts), width, height))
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
			snap, have = m.Step(now), true
			width, height = size(out)
			redraw()
			if drawn++; frames > 0 && drawn >= frames {
				return nil
			}
		case <-resize.C:
			if w, h := size(out); w != width || h != height {
				width, height = w, h
				redraw()
			}
		case k := <-keys:
			switch k {
			case 'q', 'Q', keyCtrlC:
				return nil
			case 'm', 'M':
				opts.SortByMem = true
				redraw()
			case 'p', 'P':
				opts.SortByMem = false
				redraw()
			}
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

// frame lays lines out for one full-screen repaint: clipped to the terminal,
// with the key help on the last row. Raw mode needs explicit carriage returns.
func frame(lines []string, width, height int) string {
	if body := height - 1; len(lines) > body {
		lines = lines[:max(body, 0)]
	}
	var b strings.Builder
	b.WriteString(cursorHome)
	for _, l := range lines {
		b.WriteString(clip(l, width))
		b.WriteString(clearLine + "\r\n")
	}
	b.WriteString(clearBelow)
	b.WriteString(clip(ansiDim+footer+ansiReset, width))
	return b.String()
}
