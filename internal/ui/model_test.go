package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kochj23/GPUTop/internal/collect"
	"github.com/kochj23/GPUTop/internal/monitor"
)

func str(v string) *string { return &v }

func proc(pid int, user, cmd string, pct float64, mem uint64, gpuTime float64) collect.Process {
	return collect.Process{
		PID: pid, Name: cmd, Command: cmd, User: str(user),
		GPUPercent: f64(pct), MemoryBytes: u64(mem), GPUTimeSeconds: f64(gpuTime),
	}
}

// Five active processes and one idle client, owned by two users.
func modelSnapshot() monitor.Snapshot {
	s := testSnapshot()
	s.Processes = []collect.Process{
		proc(300, "alice", "/usr/bin/python3 train.py", 40, 1<<30, 90),
		proc(100, "bob", "/usr/bin/ffmpeg -i in.mkv", 25, 3<<30, 4000),
		proc(200, "alice", "/usr/lib/Xorg :0", 5, 200<<20, 12.5),
		proc(500, "bob", "blender --background", 10, 2<<30, 300),
		proc(400, "alice", "/usr/bin/python3 serve.py", 15, 500<<20, 60),
		proc(600, "carol", "idle-client", 0, 0, 0),
	}
	return s
}

func newModel() *model {
	m := &model{}
	m.setSnapshot(modelSnapshot())
	return m
}

func pids(m *model) []int {
	rows, _ := m.rows()
	out := make([]int, len(rows))
	for i, p := range rows {
		out[i] = p.PID
	}
	return out
}

func press(m *model, keys ...key) bool {
	for _, k := range keys {
		if m.handleKey(k) {
			return true
		}
	}
	return false
}

func typed(s string) []key {
	var keys []key
	for _, r := range s {
		keys = append(keys, key{keyRune, r})
	}
	return keys
}

func eq(a, b []int) bool { return fmt.Sprint(a) == fmt.Sprint(b) }

func TestModelSorting(t *testing.T) {
	m := newModel()
	if got := pids(m); !eq(got, []int{300, 100, 400, 500, 200}) {
		t.Errorf("default (GPU%%) order = %v", got)
	}
	press(m, typed("M")...)
	if got := pids(m); !eq(got, []int{100, 500, 300, 400, 200}) {
		t.Errorf("memory order = %v", got)
	}
	press(m, typed("N")...)
	if got := pids(m); !eq(got, []int{100, 200, 300, 400, 500}) {
		t.Errorf("PID order = %v", got)
	}
	press(m, typed("I")...)
	if got := pids(m); !eq(got, []int{500, 400, 300, 200, 100}) {
		t.Errorf("inverted PID order = %v", got)
	}
	// Choosing a column again resets the inversion.
	press(m, typed("p")...)
	if got := pids(m); !eq(got, []int{300, 100, 400, 500, 200}) || m.invert {
		t.Errorf("lower-case p = %v invert=%v", got, m.invert)
	}
}

func TestModelCycleSortColumns(t *testing.T) {
	m := newModel()
	want := []sortColumn{sortMem, sortPID, sortUser, sortTime, sortCommand, sortGPU}
	for i, w := range want {
		press(m, key{code: keyF6})
		if m.sort != w {
			t.Errorf("after %d x F6 sort = %d, want %d", i+1, m.sort, w)
		}
	}
	press(m, typed("<")...)
	if m.sort != sortCommand {
		t.Errorf("< from the first column = %d, want the last", m.sort)
	}
	if got := pids(m); !eq(got, []int{100, 400, 300, 200, 500}) {
		t.Errorf("command order = %v", got)
	}
	press(m, typed("<")...) // TIME: most GPU time first
	if got := pids(m); !eq(got, []int{100, 500, 300, 400, 200}) {
		t.Errorf("time order = %v", got)
	}
	press(m, typed("<")...) // USER, ties broken by PID
	if got := pids(m); !eq(got, []int{200, 300, 400, 100, 500}) {
		t.Errorf("user order = %v", got)
	}
}

func TestModelIdleToggle(t *testing.T) {
	m := newModel()
	if _, hidden := m.rows(); hidden != 1 {
		t.Errorf("hidden idle = %d, want 1", hidden)
	}
	press(m, typed("t")...)
	rows, hidden := m.rows()
	if len(rows) != 6 || hidden != 0 {
		t.Errorf("after t: %d rows, %d hidden", len(rows), hidden)
	}
	press(m, key{code: keyF5})
	if rows, _ := m.rows(); len(rows) != 5 {
		t.Errorf("after F5: %d rows", len(rows))
	}
}

func TestModelFilter(t *testing.T) {
	m := newModel()
	press(m, key{code: keyF4})
	press(m, typed("PYTHON")...) // case-insensitive, applied as it is typed
	if got := pids(m); !eq(got, []int{300, 400}) {
		t.Errorf("filtered rows = %v", got)
	}
	press(m, key{code: keyBackspace}, key{code: keyEnter})
	if m.mode != modeNormal || m.filter != "PYTHO" {
		t.Errorf("after Enter: mode %d filter %q", m.mode, m.filter)
	}
	// Reopening edits the current filter; Esc clears it.
	press(m, typed("\\")...)
	if m.input != "PYTHO" {
		t.Errorf("filter prompt starts with %q", m.input)
	}
	press(m, key{code: keyEsc})
	if m.filter != "" || len(pids(m)) != 5 {
		t.Errorf("Esc left filter %q, %d rows", m.filter, len(pids(m)))
	}
}

func TestModelFilterKeysAreTextNotCommands(t *testing.T) {
	m := newModel()
	press(m, key{code: keyF4})
	if quit := press(m, typed("q")...); quit || m.filter != "q" {
		t.Errorf("typing q in the filter quit=%v filter=%q", quit, m.filter)
	}
	if !press(m, key{code: keyCtrlC}) {
		t.Error("Ctrl-C must quit even while typing")
	}
}

func TestModelSearch(t *testing.T) {
	m := newModel() // order: 300 100 400 500 200
	press(m, key{code: keyDown})
	press(m, typed("/")...)
	press(m, typed("py")...)
	if m.sel != 0 {
		t.Errorf("search 'py' selected row %d, want 0 (pid 300)", m.sel)
	}
	press(m, key{code: keyF3}) // next match
	if m.sel != 2 {
		t.Errorf("F3 selected row %d, want 2 (pid 400)", m.sel)
	}
	press(m, key{code: keyF3}) // wraps
	if m.sel != 0 {
		t.Errorf("second F3 selected row %d, want 0", m.sel)
	}
	press(m, key{code: keyEsc}) // cancel: back where we were
	if m.sel != 1 || m.mode != modeNormal {
		t.Errorf("after Esc sel = %d mode = %d, want 1 and normal", m.sel, m.mode)
	}
	press(m, key{code: keyF3})
	press(m, typed("blender")...)
	press(m, key{code: keyEnter})
	if m.sel != 3 {
		t.Errorf("accepted search selected row %d, want 3 (pid 500)", m.sel)
	}
	// No match leaves the selection alone.
	press(m, typed("/")...)
	press(m, typed("zzz")...)
	if m.sel != 3 {
		t.Errorf("failed search moved the selection to %d", m.sel)
	}
}

func TestModelUserFilterCycles(t *testing.T) {
	m := newModel()
	var seen []string
	for range 4 {
		press(m, typed("u")...)
		seen = append(seen, m.user)
	}
	if got := strings.Join(seen, ","); got != "alice,bob,carol," {
		t.Errorf("user cycle = %q", got)
	}
	press(m, typed("u")...)
	if got := pids(m); !eq(got, []int{300, 400, 200}) {
		t.Errorf("alice's rows = %v", got)
	}
}

func TestModelSelectionClamping(t *testing.T) {
	m := newModel()
	m.view(80, 24)
	press(m, key{code: keyUp})
	if m.sel != 0 {
		t.Errorf("Up at the top: sel = %d", m.sel)
	}
	press(m, key{code: keyEnd})
	if m.sel != 4 {
		t.Errorf("End: sel = %d, want 4", m.sel)
	}
	press(m, key{code: keyDown}, key{code: keyPgDn})
	if m.sel != 4 {
		t.Errorf("past the end: sel = %d, want 4", m.sel)
	}
	press(m, key{code: keyHome})
	if m.sel != 0 {
		t.Errorf("Home: sel = %d", m.sel)
	}
	// The list shrinking under the selection pulls it back in.
	press(m, key{code: keyEnd})
	s := modelSnapshot()
	s.Processes = s.Processes[:2]
	m.setSnapshot(s)
	if m.sel != 1 {
		t.Errorf("after the list shrank: sel = %d, want 1", m.sel)
	}
	m.setSnapshot(monitor.Snapshot{})
	if m.sel != 0 {
		t.Errorf("empty list: sel = %d", m.sel)
	}
}

func TestModelPagingAndScrolling(t *testing.T) {
	m := &model{showIdle: true}
	s := testSnapshot()
	s.Processes = nil
	for i := 1; i <= 50; i++ {
		s.Processes = append(s.Processes, proc(i, "alice", fmt.Sprintf("job-%02d", i), float64(100-i), 0, 0))
	}
	m.setSnapshot(s)
	lines := m.view(80, 20)
	if m.pageRows < 5 {
		t.Fatalf("only %d table rows in an 80x20 terminal:\n%s", m.pageRows, strings.Join(lines, "\n"))
	}
	page := m.pageRows
	press(m, key{code: keyPgDn})
	if m.sel != page {
		t.Errorf("PgDn moved to %d, want %d", m.sel, page)
	}
	out := strings.Join(m.view(80, 20), "\n")
	if !strings.Contains(out, fmt.Sprintf("job-%02d", page+1)) || strings.Contains(out, "job-01") {
		t.Errorf("view did not scroll to the selection:\n%s", out)
	}
	press(m, key{code: keyEnd})
	out = strings.Join(m.view(80, 20), "\n")
	if !strings.Contains(out, "job-50") || m.top != 50-page {
		t.Errorf("End: top = %d, want %d", m.top, 50-page)
	}
	press(m, key{code: keyPgUp}, key{code: keyPgUp})
	if m.sel != 49-2*page {
		t.Errorf("two PgUp from the end: sel = %d, want %d", m.sel, 49-2*page)
	}
}

func TestModelPauseFreezesThePicture(t *testing.T) {
	m := newModel()
	press(m, typed(" ")...)
	m.setSnapshot(monitor.Snapshot{Host: "other"})
	if m.snap.Host != "example-host" || !strings.Contains(strings.Join(m.view(120, 30), "\n"), "PAUSED") {
		t.Error("paused display took new data or does not say PAUSED")
	}
	press(m, typed(" ")...)
	m.setSnapshot(monitor.Snapshot{Host: "other"})
	if m.snap.Host != "other" {
		t.Error("resumed display ignored new data")
	}
}

func TestModelHelpOverlay(t *testing.T) {
	for _, open := range []key{{keyRune, 'h'}, {keyRune, '?'}, {code: keyF1}} {
		m := newModel()
		press(m, open)
		out := strings.Join(m.view(100, 30), "\n")
		if m.mode != modeHelp || !strings.Contains(out, "gputop keys") || !strings.Contains(out, "invert the sort order") {
			t.Errorf("help not shown for %+v:\n%s", open, out)
		}
		// Any key closes it, and that key does nothing else (q does not quit).
		if quit := press(m, typed("q")...); quit || m.mode != modeNormal {
			t.Errorf("closing help: quit=%v mode=%d", quit, m.mode)
		}
	}
}

func TestModelQuitKeys(t *testing.T) {
	for _, k := range []key{{keyRune, 'q'}, {keyRune, 'Q'}, {code: keyF10}, {code: keyCtrlC}} {
		if !newModel().handleKey(k) {
			t.Errorf("%+v does not quit", k)
		}
	}
	if newModel().handleKey(key{keyRune, 'x'}) {
		t.Error("an unbound key quit")
	}
}

func TestViewContent(t *testing.T) {
	m := newModel()
	out := strings.Join(m.view(120, 30), "\n")
	plain := stripANSI(out)
	for _, want := range []string{
		"  0[", "50.0%]", "Mem[", "1G/4G]", "Shr[", "6G/12G]",
		"AMD amdgpu [1002:1114]  58°C  33.2W  via gpu_busy_percent",
		"GPU load average: 0.42 0.31 0.12  window 1m 15s  user  example-host",
		"    PID USER      GPU  GPU%     MEM      TIME COMMAND",
		"    300 alice       0  40.0      1G   1:30.00 /usr/bin/python3 train.py",
		"    100 bob         0  25.0      3G   1:06:40 /usr/bin/ffmpeg -i in.mkv",
		"1 idle clients hidden (t shows them) | process list is partial",
		"F1Help  F3SearchF4FilterF5Idle  F6SortByF10Quit",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("view lacks %q\n---\n%s", want, plain)
		}
	}
	// The selection bar is on the first row and spans the full width.
	if !strings.Contains(out, ansiSelected+fit("    300 alice       0  40.0      1G   1:30.00 /usr/bin/python3 train.py", 120, false)+ansiReset) {
		t.Errorf("first row is not a full-width selection bar:\n%q", out)
	}
	m.snap.Privileged = true
	if !strings.Contains(stripANSI(strings.Join(m.view(120, 30), "\n")), "  root  ") {
		t.Error("header does not show root when privileged")
	}
}

func TestViewTwoColumnsWhenWide(t *testing.T) {
	m := newModel()
	second := m.snap.GPUs[0]
	second.Index, second.Name = 1, "Second GPU"
	m.snap.GPUs = append(m.snap.GPUs, second)
	wide := stripANSI(m.view(160, 40)[0])
	if !strings.Contains(wide, "  0[") || !strings.Contains(wide, "  1[") {
		t.Errorf("wide terminal: GPUs not side by side: %q", wide)
	}
	narrow := m.view(90, 40)
	if strings.Contains(stripANSI(narrow[0]), "  1[") {
		t.Errorf("narrow terminal put two GPUs on one line: %q", narrow[0])
	}
}

func TestViewNarrowDropsColumns(t *testing.T) {
	m := newModel()
	if out := stripANSI(strings.Join(m.view(65, 24), "\n")); !strings.Contains(out, "USER") || strings.Contains(out, "TIME") {
		t.Errorf("65 columns should keep USER and drop TIME:\n%s", out)
	}
	if out := stripANSI(strings.Join(m.view(50, 24), "\n")); strings.Contains(out, "USER") || !strings.Contains(out, "COMMAND") {
		t.Errorf("50 columns should drop USER and keep COMMAND:\n%s", out)
	}
}

func TestViewNotesEllipsis(t *testing.T) {
	m := newModel()
	m.snap.Notes = []string{strings.Repeat("a very long note ", 30)}
	lines := m.view(60, 20)
	notes := stripANSI(lines[len(lines)-2])
	if visibleWidth(notes) != 60 || !strings.HasSuffix(notes, ellipsis) {
		t.Errorf("notes line = %q (width %d)", notes, visibleWidth(notes))
	}
}

func TestViewPrompts(t *testing.T) {
	m := newModel()
	press(m, typed("/py")...)
	lines := m.view(80, 24)
	if bar := stripANSI(lines[len(lines)-1]); !strings.HasPrefix(bar, "Search: py_") {
		t.Errorf("search prompt = %q", bar)
	}
	press(m, key{code: keyEsc}, key{code: keyF4})
	press(m, typed("x")...)
	lines = m.view(80, 24)
	if bar := stripANSI(lines[len(lines)-1]); !strings.HasPrefix(bar, "Filter: x_") {
		t.Errorf("filter prompt = %q", bar)
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	inEscape := false
	for _, r := range s {
		switch {
		case inEscape:
			inEscape = r != 'm'
		case r == '\x1b':
			inEscape = true
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Whatever the terminal size and whatever is on screen, a frame is never
// taller or wider than the terminal.
func TestViewNeverExceedsTerminal(t *testing.T) {
	states := map[string]func(*model){
		"normal": func(*model) {},
		"help":   func(m *model) { press(m, key{code: keyF1}) },
		"search": func(m *model) { press(m, typed("/python with a long search string")...) },
		"filter": func(m *model) { press(m, key{code: keyF4}); press(m, typed("py")...) },
		"idle":   func(m *model) { press(m, typed("t")...); press(m, key{code: keyEnd}) },
		"paused": func(m *model) { press(m, typed(" u")...) },
	}
	sizes := [][2]int{{1, 1}, {2, 2}, {5, 3}, {10, 4}, {20, 5}, {30, 8}, {40, 10}, {59, 12}, {60, 6}, {72, 24}, {80, 24}, {100, 30}, {132, 43}, {250, 70}, {300, 2}, {8, 60}}
	for name, setup := range states {
		for _, gpus := range []int{0, 1, 2, 5} {
			m := newModel()
			m.snap.Processes = append(m.snap.Processes,
				proc(700, "a-very-long-user-name", "wide 漢字漢字漢字 "+strings.Repeat("argument ", 60), 1, 1, 1))
			one := m.snap.GPUs[0]
			m.snap.GPUs, m.snap.History = nil, nil
			for i := range gpus {
				g := one
				g.Index, g.Name = i, strings.Repeat("Long GPU name ", 12)
				m.snap.GPUs = append(m.snap.GPUs, g)
				m.snap.History = append(m.snap.History, []float64{0, 10, 50, 100, 30})
			}
			setup(m)
			for _, sz := range sizes {
				w, h := sz[0], sz[1]
				lines := m.view(w, h)
				if len(lines) > h {
					t.Errorf("%s, %d GPUs, %dx%d: %d lines", name, gpus, w, h, len(lines))
				}
				for i, l := range lines {
					if vw := visibleWidth(l); vw > w {
						t.Errorf("%s, %d GPUs, %dx%d: line %d is %d columns: %q", name, gpus, w, h, i, vw, stripANSI(l))
					}
				}
				// The frame adds no line break after the last line, so the
				// terminal never scrolls.
				if f := frame(lines, w, h); strings.Count(f, "\n") > h-1 {
					t.Errorf("%s, %dx%d: frame has %d line breaks", name, w, h, strings.Count(f, "\n"))
				}
			}
		}
	}
	if (&model{}).view(0, 0) != nil {
		t.Error("zero-size terminal must render nothing")
	}
}

func TestMeter(t *testing.T) {
	got := stripANSI(meter("0", 0.5, "50.0%", 25))
	if got != "  0[||||||||||     50.0%]" || visibleWidth(got) != 25 {
		t.Errorf("meter = %q (width %d)", got, visibleWidth(got))
	}
	for frac, colour := range map[float64]string{0.1: ansiGreen, 0.7: ansiYellow, 0.95: ansiRed} {
		if !strings.Contains(meter("0", frac, "", 30), colour+"|") {
			t.Errorf("meter at %.0f%% is not coloured %q", frac*100, colour)
		}
	}
	// Too narrow for a bar: label and value only, still within the width.
	if got := meter("Mem", 0.5, "1G/4G", 8); visibleWidth(got) > 8 {
		t.Errorf("narrow meter = %q", got)
	}
}

func TestCompactBytesAndGPUTime(t *testing.T) {
	for in, want := range map[uint64]string{0: "0B", 2048: "2K", 34 << 20: "34M", 512 << 30: "512G", 132608 << 20: "129.5G"} {
		if got := compactBytes(in); got != want {
			t.Errorf("compactBytes(%d) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[float64]string{0: "0:00.00", 12.5: "0:12.50", 90: "1:30.00", 4000: "1:06:40"} {
		if got := formatGPUTime(in); got != want {
			t.Errorf("formatGPUTime(%v) = %q, want %q", in, got, want)
		}
	}
}
