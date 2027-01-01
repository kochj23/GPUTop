// Package ui renders snapshots as text: a plain form for pipes and ssh
// (render.go) and the full-screen htop-style live display (model.go, tui.go).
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
	plainBarWidth = 30
	warnPercent   = 60.0 // meters turn yellow
	hotPercent    = 85.0 // ... and red
	idlePercent   = 0.05 // below this a process prints as 0.0
	fullWindow    = 15 * time.Minute

	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiRed    = "\x1b[31m"
)

var sparkRunes = []rune("▁▂▃▄▅▆▇█")

// Options control the plain-text snapshot.
type Options struct {
	SortByMem bool // process table order: memory instead of GPU %
}

// Render returns the plain-text snapshot printed by --once (and whenever
// stdout is not a terminal) as lines without trailing newlines. Scripts read
// this, so its shape is kept stable; the live display is drawn by model.
func Render(s monitor.Snapshot, o Options) []string {
	lines := []string{
		fmt.Sprintf("gputop %s - %s - sampling %s - gpu load average: %s",
			s.Version, s.Host, FormatDuration(s.WindowSeconds), FormatLoad(s.Load)),
	}
	if w := time.Duration(s.WindowSeconds * float64(time.Second)); w < fullWindow {
		lines = append(lines, fmt.Sprintf(
			"(averages cover only the %s sampled so far; 'gputop serve' keeps 1/5/15 min history)", FormatDuration(s.WindowSeconds)))
	}
	lines = append(lines, "")

	if len(s.GPUs) == 0 {
		lines = append(lines, "no GPUs found", "")
	}
	for _, g := range s.GPUs {
		lines = append(lines,
			fmt.Sprintf("GPU %d  %s  [%s]  load %s  (util via %s)", g.Index, g.Name, g.Vendor, FormatLoad(g.Load), g.UtilizationSource),
			fmt.Sprintf("  util %s %5.1f%%  temp %s  power %s",
				bar(g.UtilizationPercent, plainBarWidth), g.UtilizationPercent,
				optFloat(g.TemperatureCelsius, "%.0f C"), optFloat(g.PowerWatts, "%.1f W")),
		)
		lines = append(lines, memLine("mem ", g.MemoryUsedBytes, g.MemoryTotalBytes)...)
		lines = append(lines, memLine("shr ", g.SharedMemoryUsedBytes, g.SharedMemoryTotalBytes)...)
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
	lines = append(lines, fmt.Sprintf("%8s  %3s  %6s  %10s  %s", "PID", "GPU", "GPU%", "MEM", "NAME"))
	idle := 0
	for _, p := range procs {
		// A desktop has dozens of processes holding an idle GPU connection;
		// they stay in the JSON but would bury the table.
		if isIdle(p) {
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
		lines = append(lines, fmt.Sprintf("  (%d idle GPU clients not shown)", idle))
	}
	if s.Partial {
		lines = append(lines, "partial: some processes are not visible to this user")
	}
	if len(s.Notes) > 0 {
		lines = append(lines, "")
		for _, n := range s.Notes {
			lines = append(lines, "note: "+n)
		}
	}
	return lines
}

func memLine(label string, used, total *uint64) []string {
	switch {
	case used == nil && total == nil:
		return nil
	case used != nil && total != nil && *total > 0:
		pct := float64(*used) / float64(*total) * 100
		return []string{fmt.Sprintf("  %s %s %5.1f%%  %s / %s", label, bar(pct, plainBarWidth), pct, FormatBytes(*used), FormatBytes(*total))}
	}
	return []string{fmt.Sprintf("  %s %s / %s", label, optBytes(used), optBytes(total))}
}

// bar draws [||||    ] for a percentage.
func bar(percent float64, width int) string {
	percent = min(max(percent, 0), 100)
	filled := int(percent/100*float64(width) + 0.5)
	return "[" + strings.Repeat("|", filled) + strings.Repeat(" ", width-filled) + "]"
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

func deref[T float64 | uint64 | string](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
