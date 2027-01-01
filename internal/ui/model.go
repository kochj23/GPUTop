package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kochj23/GPUTop/internal/collect"
	"github.com/kochj23/GPUTop/internal/monitor"
)

// sortColumn is the process-table column the rows are ordered by.
type sortColumn int

const (
	sortGPU sortColumn = iota
	sortMem
	sortPID
	sortUser
	sortTime
	sortCommand
	sortColumnCount
)

type inputMode int

const (
	modeNormal inputMode = iota
	modeSearch
	modeFilter
	modeHelp
)

// Layout thresholds and column widths of the live display.
const (
	twoColumnMinWidth = 100 // lay GPU meters out in two columns from here
	columnGap         = 2
	meterLabelWidth   = 3
	meterMinInner     = 6
	sparkMaxWidth     = 24
	userMinWidth      = 60 // narrower terminals drop the USER column
	timeMinWidth      = 72 // ... and the TIME column
	notesMinHeight    = 6  // shorter terminals drop the notes line

	colPID  = 7
	colUser = 9
	colGPU  = 3
	colPct  = 5
	colMem  = 7
	colTime = 9

	ansiHeader   = "\x1b[30;42m" // table header: black on green
	ansiSelected = "\x1b[30;46m" // selection bar and key labels: black on cyan
)

// model is the whole state of the live display. It knows nothing about the
// terminal: keys go in through handleKey, lines come out of view.
type model struct {
	snap     monitor.Snapshot
	sort     sortColumn
	invert   bool
	sel, top int
	showIdle bool
	paused   bool
	mode     inputMode
	input    string // text being typed in search or filter mode
	filter   string // applied command filter
	user     string // show only this user's processes; "" shows all
	savedSel int    // selection to return to if a search is cancelled
	pageRows int    // table rows shown by the last view, for PgUp/PgDn
}

// setSnapshot installs new data unless the display is paused.
func (m *model) setSnapshot(s monitor.Snapshot) {
	if m.paused {
		return
	}
	m.snap = s
	m.clampSelection()
}

func command(p collect.Process) string {
	if p.Command != "" {
		return p.Command
	}
	return p.Name
}

func isIdle(p collect.Process) bool {
	return deref(p.GPUPercent) < idlePercent && deref(p.MemoryBytes) == 0
}

// rows returns the processes to show, filtered and sorted, plus how many
// idle clients were left out.
func (m *model) rows() (rows []collect.Process, hiddenIdle int) {
	for _, p := range m.snap.Processes {
		if m.user != "" && deref(p.User) != m.user {
			continue
		}
		if m.filter != "" && !containsFold(command(p), m.filter) {
			continue
		}
		if !m.showIdle && isIdle(p) {
			hiddenIdle++
			continue
		}
		rows = append(rows, p)
	}
	// compare returns <0 when a belongs before b in the column's natural
	// order: biggest first for quantities, alphabetical for text.
	compare := func(a, b collect.Process) int {
		switch m.sort {
		case sortMem:
			return cmpDesc(deref(a.MemoryBytes), deref(b.MemoryBytes))
		case sortPID:
			return a.PID - b.PID
		case sortUser:
			return strings.Compare(deref(a.User), deref(b.User))
		case sortTime:
			return cmpDesc(deref(a.GPUTimeSeconds), deref(b.GPUTimeSeconds))
		case sortCommand:
			return strings.Compare(strings.ToLower(command(a)), strings.ToLower(command(b)))
		}
		return cmpDesc(deref(a.GPUPercent), deref(b.GPUPercent))
	}
	sort.SliceStable(rows, func(i, j int) bool {
		c := compare(rows[i], rows[j])
		if m.invert {
			c = -c
		}
		if c != 0 {
			return c < 0
		}
		if rows[i].PID != rows[j].PID {
			return rows[i].PID < rows[j].PID
		}
		return rows[i].GPUIndex < rows[j].GPUIndex
	})
	return rows, hiddenIdle
}

func cmpDesc[T float64 | uint64](a, b T) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	}
	return 0
}

func (m *model) clampSelection() {
	rows, _ := m.rows()
	m.sel = min(max(m.sel, 0), max(len(rows)-1, 0))
}

// users lists the distinct owners in the current snapshot, sorted.
func (m *model) users() []string {
	seen := map[string]bool{}
	var users []string
	for _, p := range m.snap.Processes {
		if u := deref(p.User); u != "" && !seen[u] {
			seen[u] = true
			users = append(users, u)
		}
	}
	sort.Strings(users)
	return users
}

// handleKey applies one key and reports whether to quit.
func (m *model) handleKey(k key) (quit bool) {
	defer m.clampSelection()
	if k.code == keyCtrlC {
		return true
	}
	switch m.mode {
	case modeHelp:
		m.mode = modeNormal // any key closes the overlay
		return false
	case modeSearch, modeFilter:
		m.handleInputKey(k)
		return false
	}

	page := max(m.pageRows, 1)
	switch k.code {
	case keyUp:
		m.sel--
	case keyDown:
		m.sel++
	case keyPgUp:
		m.sel -= page
	case keyPgDn:
		m.sel += page
	case keyHome:
		m.sel = 0
	case keyEnd:
		rows, _ := m.rows()
		m.sel = len(rows) - 1
	case keyF1:
		m.mode = modeHelp
	case keyF3:
		m.startInput(modeSearch)
	case keyF4:
		m.startInput(modeFilter)
	case keyF5:
		m.showIdle = !m.showIdle
	case keyF6:
		m.cycleSort(1)
	case keyF10:
		return true
	case keyRune:
		switch k.r {
		case 'q', 'Q':
			return true
		case 'p', 'P':
			m.sort, m.invert = sortGPU, false
		case 'm', 'M':
			m.sort, m.invert = sortMem, false
		case 'n', 'N':
			m.sort, m.invert = sortPID, false
		case '>', '.':
			m.cycleSort(1)
		case '<', ',':
			m.cycleSort(-1)
		case 'i', 'I':
			m.invert = !m.invert
		case '/':
			m.startInput(modeSearch)
		case '\\':
			m.startInput(modeFilter)
		case 'u', 'U':
			m.cycleUser()
		case 't', 'T':
			m.showIdle = !m.showIdle
		case ' ':
			m.paused = !m.paused
		case 'h', 'H', '?':
			m.mode = modeHelp
		}
	}
	return false
}

func (m *model) cycleSort(step int) {
	m.sort = (m.sort + sortColumn(step) + sortColumnCount) % sortColumnCount
	m.invert = false
}

// cycleUser steps the user filter through "everyone" and each owner.
func (m *model) cycleUser() {
	order := append([]string{""}, m.users()...)
	current := 0
	for i, u := range order {
		if u == m.user {
			current = i
		}
	}
	m.user, m.sel = order[(current+1)%len(order)], 0
}

func (m *model) startInput(mode inputMode) {
	m.mode, m.savedSel, m.input = mode, m.sel, ""
	if mode == modeFilter {
		m.input = m.filter
	}
}

func (m *model) handleInputKey(k key) {
	switch k.code {
	case keyEsc:
		if m.mode == modeSearch {
			m.sel = m.savedSel
		} else {
			m.filter = ""
		}
		m.mode = modeNormal
		return
	case keyEnter:
		m.mode = modeNormal
		return
	case keyF3:
		if m.mode == modeSearch {
			m.searchFrom(m.sel + 1)
		}
		return
	case keyBackspace:
		if r := []rune(m.input); len(r) > 0 {
			m.input = string(r[:len(r)-1])
		}
	case keyRune:
		if !printable(k.r) {
			return
		}
		m.input += string(k.r)
	default:
		return
	}
	if m.mode == modeFilter {
		m.filter, m.sel = m.input, 0
		return
	}
	m.searchFrom(0)
}

// searchFrom moves the selection to the first row at or after start whose
// command contains the search text, wrapping round; no match leaves it.
func (m *model) searchFrom(start int) {
	rows, _ := m.rows()
	if m.input == "" || len(rows) == 0 {
		return
	}
	for i := range rows {
		idx := (start + i) % len(rows)
		if containsFold(command(rows[idx]), m.input) {
			m.sel = idx
			return
		}
	}
}

// view renders the display: at most height lines, none wider than width.
func (m *model) view(width, height int) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	var lines []string
	if m.mode == modeHelp {
		lines = helpLines()
	} else {
		lines = m.mainLines(width, height)
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, l := range lines {
		lines[i] = clip(l, width)
	}
	return lines
}

func (m *model) mainLines(width, height int) []string {
	rows, hiddenIdle := m.rows()

	// The key bar always gets the last row and the notes line the one above
	// when there is room; the header gives way before the table does.
	reserved := 1
	if height >= notesMinHeight {
		reserved = 2
	}
	header := m.headerLines(width)
	if room := max(height-reserved-2, 0); len(header) > room {
		header = header[:room]
	}
	lines := header
	remaining := height - len(lines) - reserved
	showUser, showTime := m.columns(width)
	if remaining >= 1 {
		lines = append(lines, m.tableHeader(width, showUser, showTime))
		remaining--
	}
	visible := max(remaining, 0)
	m.pageRows = max(visible, 1)

	// Scroll so the selection is on screen and no space is wasted below.
	m.sel = min(max(m.sel, 0), max(len(rows)-1, 0))
	m.top = min(m.top, m.sel)
	if visible > 0 && m.sel >= m.top+visible {
		m.top = m.sel - visible + 1
	}
	m.top = max(min(m.top, len(rows)-visible), 0)

	for i := 0; i < visible; i++ {
		idx := m.top + i
		switch {
		case idx < len(rows):
			row := fit(tableRow(rows[idx], showUser, showTime), width, false)
			if idx == m.sel {
				row = ansiSelected + row + ansiReset
			}
			lines = append(lines, row)
		case idx == 0:
			lines = append(lines, ansiDim+fit("  (no GPU processes to show)", width, true)+ansiReset)
		default:
			lines = append(lines, "")
		}
	}
	if reserved == 2 {
		lines = append(lines, m.notesLine(width, hiddenIdle))
	}
	return append(lines, m.keyBar(width))
}

// columns decides which optional columns fit and have data.
func (m *model) columns(width int) (showUser, showTime bool) {
	for _, p := range m.snap.Processes {
		showUser = showUser || p.User != nil
		showTime = showTime || p.GPUTimeSeconds != nil
	}
	return showUser && width >= userMinWidth, showTime && width >= timeMinWidth
}

// headerLines is the meter area: one cell per GPU, in two columns when the
// terminal is wide enough, then the load-average line.
func (m *model) headerLines(width int) []string {
	var lines []string
	cols := 1
	if len(m.snap.GPUs) >= 2 && width >= twoColumnMinWidth {
		cols = 2
	}
	cellWidth := (width - (cols-1)*columnGap) / cols
	for i := 0; i < len(m.snap.GPUs); i += cols {
		var cells [][]string
		tallest := 0
		for c := 0; c < cols && i+c < len(m.snap.GPUs); c++ {
			var hist []float64
			if i+c < len(m.snap.History) {
				hist = m.snap.History[i+c]
			}
			cell := gpuCell(m.snap.GPUs[i+c], hist, cellWidth)
			cells = append(cells, cell)
			tallest = max(tallest, len(cell))
		}
		for row := 0; row < tallest; row++ {
			var b strings.Builder
			for c, cell := range cells {
				text := ""
				if row < len(cell) {
					text = cell[row]
				}
				if c > 0 {
					b.WriteString(strings.Repeat(" ", columnGap))
				}
				// Pad by visible width: cells carry colour codes.
				b.WriteString(text + strings.Repeat(" ", max(cellWidth-visibleWidth(text), 0)))
			}
			lines = append(lines, b.String())
		}
	}
	if len(m.snap.GPUs) == 0 {
		lines = append(lines, "  no GPUs found")
	}

	who := "user"
	if m.snap.Privileged {
		who = "root"
	}
	status := fmt.Sprintf("  GPU load average: %s%.2f %.2f %.2f%s  window %s  %s  %s  gputop %s",
		ansiBold, m.snap.Load.Load1, m.snap.Load.Load5, m.snap.Load.Load15, ansiReset,
		FormatDuration(m.snap.WindowSeconds), who, m.snap.Host, m.snap.Version)
	if m.paused {
		status += "  " + ansiYellow + "PAUSED" + ansiReset
	}
	if m.filter != "" {
		status += "  filter:" + m.filter
	}
	if m.user != "" {
		status += "  user:" + m.user
	}
	return append(lines, status)
}

// gpuCell renders one GPU as htop-style meters, each exactly width columns
// or shorter.
func gpuCell(g monitor.GPU, history []float64, width int) []string {
	lines := []string{
		meter(fmt.Sprint(g.Index), g.UtilizationPercent/100, fmt.Sprintf("%.1f%%", g.UtilizationPercent), width),
	}
	if m, ok := memMeter("Mem", g.MemoryUsedBytes, g.MemoryTotalBytes, width); ok {
		lines = append(lines, m)
	}
	if m, ok := memMeter("Shr", g.SharedMemoryUsedBytes, g.SharedMemoryTotalBytes, width); ok {
		lines = append(lines, m)
	}
	info := strings.Repeat(" ", meterLabelWidth+1) + g.Name
	if g.TemperatureCelsius != nil {
		info += fmt.Sprintf("  %.0f°C", *g.TemperatureCelsius)
	}
	if g.PowerWatts != nil {
		info += fmt.Sprintf("  %.1fW", *g.PowerWatts)
	}
	info += "  via " + g.UtilizationSource
	info = strings.TrimRight(fit(info, width, true), " ")
	if room := min(width-visibleWidth(info)-2, sparkMaxWidth); room >= 4 && len(history) > 0 {
		info += "  " + ansiGreen + sparkline(history, room) + ansiReset
	}
	return append(lines, ansiDim+info+ansiReset)
}

func memMeter(label string, used, total *uint64, width int) (string, bool) {
	switch {
	case used == nil:
		return "", false
	case total == nil || *total == 0:
		return meter(label, 0, compactBytes(*used), width), true
	}
	return meter(label, float64(*used)/float64(*total), compactBytes(*used)+"/"+compactBytes(*total), width), true
}

// meter draws `lbl[||||||     text]`: the bar fills from the left, the text
// sits at the right end inside the brackets, and the bar is coloured by
// level.
func meter(label string, fraction float64, text string, width int) string {
	inner := width - meterLabelWidth - 2
	if inner < meterMinInner {
		return clip(fitLeft(label, meterLabelWidth)+" "+text, max(width, 1))
	}
	fraction = min(max(fraction, 0), 1)
	filled := int(fraction*float64(inner) + 0.5)
	cells := []rune(strings.Repeat("|", filled) + strings.Repeat(" ", inner-filled))
	textRunes := []rune(text)
	if len(textRunes) > inner {
		textRunes = textRunes[:inner]
	}
	copy(cells[inner-len(textRunes):], textRunes)

	colour := ansiGreen
	if fraction*100 >= hotPercent {
		colour = ansiRed
	} else if fraction*100 >= warnPercent {
		colour = ansiYellow
	}
	return ansiBold + fitLeft(label, meterLabelWidth) + ansiReset + "[" +
		colour + string(cells[:filled]) + ansiReset + string(cells[filled:]) + "]"
}

func (m *model) tableHeader(width int, showUser, showTime bool) string {
	type column struct {
		title string
		width int // 0: takes the rest of the line
		right bool
		sort  sortColumn
		show  bool
	}
	columns := []column{
		{"PID", colPID, true, sortPID, true},
		{"USER", colUser, false, sortUser, showUser},
		{"GPU", colGPU, true, -1, true},
		{"GPU%", colPct, true, sortGPU, true},
		{"MEM", colMem, true, sortMem, true},
		{"TIME", colTime, true, sortTime, showTime},
		{"COMMAND", 0, false, sortCommand, true},
	}
	var b strings.Builder
	used := 0
	for _, c := range columns {
		if !c.show {
			continue
		}
		text := c.title
		switch {
		case c.width == 0:
			text = fit(text, max(width-used, 0), false)
		case c.right:
			text = fitLeft(text, c.width) + " "
		default:
			text = fit(text, c.width, false) + " "
		}
		used += visibleWidth(text)
		style := ansiHeader
		if c.sort == m.sort {
			style = ansiSelected + ansiBold // the sort column stands out, as in htop
		}
		b.WriteString(style + text + ansiReset)
	}
	return b.String()
}

func tableRow(p collect.Process, showUser, showTime bool) string {
	var b strings.Builder
	b.WriteString(fitLeft(fmt.Sprint(p.PID), colPID) + " ")
	if showUser {
		user := "-"
		if p.User != nil {
			user = *p.User
		}
		b.WriteString(fit(user, colUser, true) + " ")
	}
	b.WriteString(fitLeft(fmt.Sprint(p.GPUIndex), colGPU) + " ")
	b.WriteString(fitLeft(optFloat(p.GPUPercent, "%.1f"), colPct) + " ")
	mem := "n/a"
	if p.MemoryBytes != nil {
		mem = compactBytes(*p.MemoryBytes)
	}
	b.WriteString(fitLeft(mem, colMem) + " ")
	if showTime {
		t := "n/a"
		if p.GPUTimeSeconds != nil {
			t = formatGPUTime(*p.GPUTimeSeconds)
		}
		b.WriteString(fitLeft(t, colTime) + " ")
	}
	b.WriteString(command(p))
	return b.String()
}

// notesLine is the one-line summary of what is partial or estimated,
// truncated with an ellipsis rather than wrapped.
func (m *model) notesLine(width, hiddenIdle int) string {
	var parts []string
	if hiddenIdle > 0 {
		parts = append(parts, fmt.Sprintf("%d idle clients hidden (t shows them)", hiddenIdle))
	}
	parts = append(parts, m.snap.Notes...)
	style := ansiDim
	if m.snap.Partial {
		style = ansiYellow
	}
	return style + strings.TrimRight(fit(strings.Join(parts, " | "), width, true), " ") + ansiReset
}

var barKeys = []struct{ key, label string }{
	{"F1", "Help"}, {"F3", "Search"}, {"F4", "Filter"}, {"F5", "Idle"}, {"F6", "SortBy"}, {"F10", "Quit"},
}

const barLabelWidth = 6

// keyBar is the bottom row: htop's function-key bar, or the prompt while
// typing a search or filter.
func (m *model) keyBar(width int) string {
	switch m.mode {
	case modeSearch:
		return ansiSelected + fit("Search: "+m.input+"_   (Enter keep, Esc cancel, F3 next)", width, true) + ansiReset
	case modeFilter:
		return ansiSelected + fit("Filter: "+m.input+"_   (Enter keep, Esc clear)", width, true) + ansiReset
	}
	var b strings.Builder
	used := 0
	for _, k := range barKeys {
		if used+len(k.key)+barLabelWidth > width {
			break // narrow terminal: show the keys that fit
		}
		b.WriteString(k.key + ansiSelected + fit(k.label, barLabelWidth, false) + ansiReset)
		used += len(k.key) + barLabelWidth
	}
	return b.String()
}

func helpLines() []string {
	return []string{
		ansiBold + "gputop keys" + ansiReset,
		"",
		"  Up Down PgUp PgDn Home End   move the selection, scroll",
		"  P  M  N                      sort by GPU %, memory, PID",
		"  <  >  F6                     previous / next sort column",
		"  I                            invert the sort order",
		"  /  F3                        search by command (Enter keep, Esc cancel, F3 next)",
		"  \\  F4                        filter by command (Enter keep, Esc clear)",
		"  u                            show one user's processes (cycles)",
		"  t  F5                        show or hide idle GPU clients",
		"  Space                        pause / resume updates",
		"  h  ?  F1                     this help",
		"  q  F10  Ctrl-C               quit",
		"",
		"  GPU%  share of the GPU over the last interval",
		"  MEM   GPU memory held by the process",
		"  TIME  GPU time accumulated by the process's open GPU clients",
		"",
		ansiDim + "Press any key to return." + ansiReset,
	}
}

// compactBytes prints a size the way htop does in meters: 123.5G, 512G, 34M.
func compactBytes(b uint64) string {
	const kib, mib, gib = 1 << 10, 1 << 20, 1 << 30
	switch {
	case b >= gib:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(b)/gib), ".0") + "G"
	case b >= mib:
		return fmt.Sprintf("%.0fM", float64(b)/mib)
	case b >= kib:
		return fmt.Sprintf("%.0fK", float64(b)/kib)
	}
	return fmt.Sprintf("%dB", b)
}

// formatGPUTime prints seconds as m:ss.cc, or h:mm:ss from an hour up.
func formatGPUTime(seconds float64) string {
	const minute, hour = 60, 3600
	if seconds >= hour {
		s := int(seconds)
		return fmt.Sprintf("%d:%02d:%02d", s/hour, s%hour/minute, s%minute)
	}
	return fmt.Sprintf("%d:%05.2f", int(seconds)/minute, seconds-float64(int(seconds)/minute*minute))
}
