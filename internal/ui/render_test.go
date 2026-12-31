package ui

import (
	"strings"
	"testing"

	"github.com/kochj23/GPUTop/internal/collect"
	"github.com/kochj23/GPUTop/internal/monitor"
)

func u64(v uint64) *uint64   { return &v }
func f64(v float64) *float64 { return &v }

func testSnapshot() monitor.Snapshot {
	return monitor.Snapshot{
		Host: "example-host", Version: "0.1.0", WindowSeconds: 75,
		Load: monitor.Load{Load1: 0.42, Load5: 0.31, Load15: 0.12},
		GPUs: []monitor.GPU{{GPU: collect.GPU{
			Index: 0, Name: "AMD amdgpu [1002:1114]", Vendor: "AMD",
			UtilizationPercent: 50, UtilizationSource: collect.SourceBusyFile,
			MemoryUsedBytes: u64(1 << 30), MemoryTotalBytes: u64(4 << 30),
			SharedMemoryUsedBytes: u64(6 << 30), SharedMemoryTotalBytes: u64(12 << 30),
			TemperatureCelsius: f64(58), PowerWatts: f64(33.2),
		}, Load: monitor.Load{Load1: 0.42, Load5: 0.31, Load15: 0.12}}},
		Processes: []collect.Process{
			{PID: 10, Name: "small-busy", GPUIndex: 0, GPUPercent: f64(40), MemoryBytes: u64(1 << 20)},
			{PID: 20, Name: "big-quiet", GPUIndex: 0, GPUPercent: f64(5), MemoryBytes: u64(3 << 30)},
			{PID: 30, Name: "idle-client", GPUIndex: 0, GPUPercent: f64(0)},
			{PID: 40, Name: "nvidia-style", GPUIndex: 0, MemoryBytes: u64(2 << 30)},
		},
		Partial: true,
		Notes:   []string{"process list is partial: 5 of 9 processes are not readable"},
		History: [][]float64{{0, 25, 50, 100}},
	}
}

func TestRenderPlain(t *testing.T) {
	out := strings.Join(Render(testSnapshot(), Options{}), "\n")
	if strings.Contains(out, "\x1b") {
		t.Error("plain output contains escape codes")
	}
	for _, want := range []string{
		"gputop 0.1.0 - example-host - sampling 1m 15s - gpu load average: 0.42, 0.31, 0.12",
		"averages cover only the 1m 15s sampled so far",
		"GPU 0  AMD amdgpu [1002:1114]  [AMD]  load 0.42, 0.31, 0.12  (util via gpu_busy_percent)",
		"util [|||||||||||||||               ]  50.0%  temp 58 C  power 33.2 W",
		"mem  [||||||||                      ]  25.0%  1.0 GiB / 4.0 GiB",
		"shr  [|||||||||||||||               ]  50.0%  6.0 GiB / 12.0 GiB",
		"      10    0    40.0       1 MiB  small-busy",
		"      40    0     n/a     2.0 GiB  nvidia-style",
		"(1 idle GPU clients not shown)",
		"partial: some processes are not visible to this user",
		"note: process list is partial: 5 of 9",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plain output lacks %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, "idle-client") || strings.Contains(out, "  hist ") {
		t.Errorf("plain output shows idle client or sparkline:\n%s", out)
	}
}

func rowOf(lines []string, name string) int {
	for i, l := range lines {
		if strings.HasSuffix(l, name) {
			return i
		}
	}
	return -1
}

func TestRenderSortOrder(t *testing.T) {
	byGPU := Render(testSnapshot(), Options{})
	if !(rowOf(byGPU, "small-busy") < rowOf(byGPU, "big-quiet")) {
		t.Error("default order is not by GPU %")
	}
	byMem := Render(testSnapshot(), Options{SortByMem: true})
	if !(rowOf(byMem, "big-quiet") < rowOf(byMem, "nvidia-style") && rowOf(byMem, "nvidia-style") < rowOf(byMem, "small-busy")) {
		t.Error("memory order is wrong")
	}
}

func TestRenderUnknownValues(t *testing.T) {
	s := testSnapshot()
	g := &s.GPUs[0]
	g.TemperatureCelsius, g.PowerWatts, g.MemoryTotalBytes, g.SharedMemoryUsedBytes, g.SharedMemoryTotalBytes = nil, nil, nil, nil, nil
	out := strings.Join(Render(s, Options{}), "\n")
	if !strings.Contains(out, "temp n/a  power n/a") || !strings.Contains(out, "mem  1.0 GiB / n/a") || strings.Contains(out, "shr ") {
		t.Errorf("unknown values rendered wrongly:\n%s", out)
	}
}

func TestRenderNoGPUs(t *testing.T) {
	out := strings.Join(Render(monitor.Snapshot{Host: "example-host"}, Options{}), "\n")
	if !strings.Contains(out, "no GPUs found") || !strings.Contains(out, "(no GPU processes visible)") {
		t.Errorf("empty snapshot:\n%s", out)
	}
}

func TestRenderFullWindowDropsCaveat(t *testing.T) {
	s := testSnapshot()
	s.WindowSeconds = 3600
	out := strings.Join(Render(s, Options{}), "\n")
	if strings.Contains(out, "averages cover only") || !strings.Contains(out, "sampling 1h 00m") {
		t.Errorf("full window:\n%s", out)
	}
}

func TestRenderColorHasSparkline(t *testing.T) {
	out := strings.Join(Render(testSnapshot(), Options{Color: true, Width: 100}), "\n")
	if !strings.Contains(out, "▁▂▄█") || !strings.Contains(out, "\x1b[") {
		t.Errorf("colour output lacks sparkline or colour:\n%q", out)
	}
}

func TestBar(t *testing.T) {
	for pct, want := range map[float64]string{0: "[          ]", 50: "[|||||     ]", 100: "[||||||||||]", 250: "[||||||||||]", -5: "[          ]"} {
		if got := bar(pct, 10, false); got != want {
			t.Errorf("bar(%v) = %q, want %q", pct, got, want)
		}
	}
}

func TestClip(t *testing.T) {
	if got := clip("hello world", 5); got != "hello" {
		t.Errorf("clip plain = %q", got)
	}
	// Escape sequences take no columns, and a cut line still resets colour.
	if got := clip("\x1b[32mgreen\x1b[0m tail", 3); got != "\x1b[32mgre\x1b[0m\x1b[0m" {
		t.Errorf("clip coloured = %q", got)
	}
	if got := clip("▁▂▃▄", 2); got != "▁▂" {
		t.Errorf("clip counts bytes, not runes: %q", got)
	}
	if got := clip("short", 0); got != "short" {
		t.Errorf("width 0 must not clip: %q", got)
	}
}

func TestFrameFitsTerminal(t *testing.T) {
	lines := Render(testSnapshot(), Options{Color: true, Width: 40})
	f := frame(lines, 40, 6)
	if got := strings.Count(f, "\r\n"); got != 5 {
		t.Errorf("frame for 6 rows has %d line breaks, want 5 (5 body rows + footer)", got)
	}
	if !strings.HasPrefix(f, cursorHome) || !strings.Contains(f, "q quit") {
		t.Errorf("frame = %q", f)
	}
}

func TestFormatters(t *testing.T) {
	for in, want := range map[float64]string{3: "3s", 75: "1m 15s", 3725: "1h 02m"} {
		if got := FormatDuration(in); got != want {
			t.Errorf("FormatDuration(%v) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[uint64]string{512: "512 B", 2048: "2 KiB", 5 << 20: "5 MiB", 3 << 29: "1.5 GiB"} {
		if got := FormatBytes(in); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
