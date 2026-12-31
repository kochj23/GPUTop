// Package ui renders snapshots as text: a plain form for pipes and ssh, and
// an ANSI-coloured form drawn repeatedly by the live display.
package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kochj23/GPUTop/internal/collect"
	"github.com/kochj23/GPUTop/internal/monitor"
)

const (
	defaultBarWidth = 30
	minBarWidth     = 10
	maxBarWidth     = 50
	barMargin       = 44 // columns a bar line needs besides the bar itself
	warnPercent     = 60.0
	hotPercent      = 85.0
	idlePercent     = 0.05 // below this a process prints as 0.0
	fullWindow      = 15 * time.Minute

	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiRed    = "\x1b[31m"
	ansiCyan   = "\x1b[36m"
)

var sparkRunes = []rune("▁▂▃▄▅▆▇█")

// Options control rendering.
type Options struct {
	Color     bool // ANSI colours and the sparkline (live display only)
	Width     int  // terminal width; 0 means unlimited
	SortByMem bool // process table order: memory instead of GPU %
}

// Render returns the display as lines without trailing newlines.
func Render(s monitor.Snapshot, o Options) []string {
	style := func(code, text string) string {
		if !o.Color {
			return text
		}
		return code + text + ansiReset
	}
	barWidth := defaultBarWidth
	if o.Width > 0 {
		barWidth = clampInt(o.Width-barMargin, minBarWidth, maxBarWidth)
	}

	lines := []string{
		style(ansiBold, fmt.Sprintf("gputop %s - %s - sampling %s - gpu load average: %s",
			s.Version, s.Host, FormatDuration(s.WindowSeconds), FormatLoad(s.Load))),
	}
	if w := time.Duration(s.WindowSeconds * float64(time.Second)); w < fullWindow {
		lines = append(lines, style(ansiDim, fmt.Sprintf(
			"(averages cover only the %s sampled so far; 'gputop serve' keeps 1/5/15 min history)", FormatDuration(s.WindowSeconds))))
	}
	lines = append(lines, "")

	if len(s.GPUs) == 0 {
		lines = append(lines, "no GPUs found", "")
	}
	for i, g := range s.GPUs {
		lines = append(lines,
			style(ansiCyan, fmt.Sprintf("GPU %d  %s  [%s]", g.Index, g.Name, g.Vendor))+
				fmt.Sprintf("  load %s  (util via %s)", FormatLoad(g.Load), g.UtilizationSource),
			fmt.Sprintf("  util %s %5.1f%%  temp %s  power %s",
				bar(g.UtilizationPercent, barWidth, o.Color), g.UtilizationPercent,
				optFloat(g.TemperatureCelsius, "%.0f C"), optFloat(g.PowerWatts, "%.1f W")),
		)
		lines = append(lines, memLine("mem ", g.MemoryUsedBytes, g.MemoryTotalBytes, barWidth, o.Color)...)
		lines = append(lines, memLine("shr ", g.SharedMemoryUsedBytes, g.SharedMemoryTotalBytes, barWidth, o.Color)...)
		if o.Color && i < len(s.History) {
			lines = append(lines, "  hist "+style(ansiGreen, sparkline(s.History[i], barWidth)))
		}
		lines = append(lines, "")
	}

	procs := append([]collect.Process(nil), s.Processes...)
	sort.SliceStable(procs, func(i, j int) bool {
		pi, pj := deref(procs[i].GPUPercent), deref(procs[j].GPUPercent)
		mi, mj := deref(procs[i].MemoryBytes), deref(procs[j].MemoryBytes)
		if o.SortByMem {
			if mi != mj {
				return mi > mj
			}
			return pi > pj
		}
		if pi != pj {
			return pi > pj
		}
		return mi > mj
	})
	lines = append(lines, style(ansiBold, fmt.Sprintf("%8s  %3s  %6s  %10s  %s", "PID", "GPU", "GPU%", "MEM", "NAME")))
	idle := 0
	for _, p := range procs {
		// A desktop has dozens of processes holding an idle GPU connection;
		// they stay in the JSON but would bury the table.
		if deref(p.GPUPercent) < idlePercent && deref(p.MemoryBytes) == 0 {
			idle++
			continue
		}
		lines = append(lines, fmt.Sprintf("%8d  %3d  %6s  %10s  %s",
			p.PID, p.GPUIndex, optFloat(p.GPUPercent, "%.1f"), optBytes(p.MemoryBytes), p.Name))
	}
	switch {
	case len(procs) == 0:
		lines = append(lines, "  (no GPU processes visible)")
	case idle > 0:
		lines = append(lines, style(ansiDim, fmt.Sprintf("  (%d idle GPU clients not shown)", idle)))
	}
	if s.Partial {
		lines = append(lines, style(ansiYellow, "partial: some processes are not visible to this user"))
	}
	if len(s.Notes) > 0 {
		lines = append(lines, "")
		for _, n := range s.Notes {
			lines = append(lines, style(ansiDim, "note: "+n))
		}
	}
	return lines
}

func memLine(label string, used, total *uint64, width int, color bool) []string {
	switch {
	case used == nil && total == nil:
		return nil
	case used != nil && total != nil && *total > 0:
		pct := float64(*used) / float64(*total) * 100
		return []string{fmt.Sprintf("  %s %s %5.1f%%  %s / %s", label, bar(pct, width, color), pct, FormatBytes(*used), FormatBytes(*total))}
	}
	return []string{fmt.Sprintf("  %s %s / %s", label, optBytes(used), optBytes(total))}
}

// bar draws [||||    ] for a percentage.
func bar(percent float64, width int, color bool) string {
	percent = min(max(percent, 0), 100)
	filled := int(percent/100*float64(width) + 0.5)
	body := strings.Repeat("|", filled)
	if color {
		code := ansiGreen
		if percent >= hotPercent {
			code = ansiRed
		} else if percent >= warnPercent {
			code = ansiYellow
		}
		body = code + body + ansiReset
	}
	return "[" + body + strings.Repeat(" ", width-filled) + "]"
}

// sparkline draws the most recent width samples (percentages).
func sparkline(history []float64, width int) string {
	if len(history) > width {
		history = history[len(history)-width:]
	}
	var b strings.Builder
	for _, v := range history {
		i := int(min(max(v, 0), 100) / 100 * float64(len(sparkRunes)-1))
		b.WriteRune(sparkRunes[i])
	}
	return b.String()
}

// FormatLoad prints the three averages uptime-style.
func FormatLoad(l monitor.Load) string {
	return fmt.Sprintf("%.2f, %.2f, %.2f", l.Load1, l.Load5, l.Load15)
}

// FormatDuration prints seconds as 42s, 3m 05s or 2h 07m.
func FormatDuration(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

// FormatBytes prints a size in binary units.
func FormatBytes(b uint64) string {
	const kib, mib, gib = 1 << 10, 1 << 20, 1 << 30
	switch {
	case b >= gib:
		return fmt.Sprintf("%.1f GiB", float64(b)/gib)
	case b >= mib:
		return fmt.Sprintf("%.0f MiB", float64(b)/mib)
	case b >= kib:
		return fmt.Sprintf("%.0f KiB", float64(b)/kib)
	}
	return fmt.Sprintf("%d B", b)
}

func optFloat(v *float64, format string) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf(format, *v)
}

func optBytes(v *uint64) string {
	if v == nil {
		return "n/a"
	}
	return FormatBytes(*v)
}

func deref[T float64 | uint64](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

func clampInt(v, lo, hi int) int { return min(max(v, lo), hi) }

// clip cuts a line to width visible columns, passing ANSI colour sequences
// through uncounted so a cut never leaves the terminal in a colour.
func clip(line string, width int) string {
	if width <= 0 {
		return line
	}
	var b strings.Builder
	visible, inEscape, styled := 0, false, false
	for _, r := range line {
		switch {
		case inEscape:
			b.WriteRune(r)
			inEscape = r != 'm'
		case r == '\x1b':
			b.WriteRune(r)
			inEscape, styled = true, true
		case visible < width:
			b.WriteRune(r)
			visible++
		}
	}
	if styled {
		b.WriteString(ansiReset)
	}
	return b.String()
}
