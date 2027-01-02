package collect

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	// Fixtures are checked out with CRLF on some Windows setups.
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func findProc(t *testing.T, procs []Process, pid, gpu int) Process {
	t.Helper()
	for _, p := range procs {
		if p.PID == pid && p.GPUIndex == gpu {
			return p
		}
	}
	t.Fatalf("no process pid=%d gpu=%d in %+v", pid, gpu, procs)
	return Process{}
}

// --- macOS ioreg -----------------------------------------------------------

func TestParseIORegAccelerator(t *testing.T) {
	accels := parseIOReg(fixture(t, "ioreg_t0.txt"))
	if len(accels) != 1 {
		t.Fatalf("got %d accelerators, want 1", len(accels))
	}
	a := accels[0]
	if a.Model != "Apple M5 Pro" || a.Cores != 20 || a.Class != "AGXAcceleratorG17X" {
		t.Errorf("identity = %q %d %q", a.Model, a.Cores, a.Class)
	}
	if !a.HasUtil || a.Util != 4 {
		t.Errorf("util = %v (has %v), want 4", a.Util, a.HasUtil)
	}
	// Must be "In use system memory", not "In use system memory (driver)".
	if !a.HasMem || a.InUse != 917274624 {
		t.Errorf("in-use memory = %d, want 917274624", a.InUse)
	}
	if len(a.Clients) != 11 {
		t.Errorf("got %d clients, want 11", len(a.Clients))
	}
}

func TestParseIORegClientsSumQueues(t *testing.T) {
	var windowServer uint64
	for _, c := range parseIOReg(fixture(t, "ioreg_t0.txt"))[0].Clients {
		if c.PID == 175 {
			if c.Name != "WindowServer" || c.ID == "" {
				t.Errorf("client = %+v", c)
			}
			windowServer += c.GPUTimeNs
		}
	}
	if windowServer != 27231460984041 {
		t.Errorf("WindowServer GPU time = %d, want 27231460984041", windowServer)
	}
}

func TestIORegReadingPerProcessDelta(t *testing.T) {
	var s ioregState
	const ram = 64 << 30
	first := s.reading(fixture(t, "ioreg_t0.txt"), t0, macExtra{TotalMem: ram})
	if p := findProc(t, first.Processes, 175, 0); p.GPUPercent != nil {
		t.Errorf("first sample has GPU%% %v, want nil (no delta yet)", *p.GPUPercent)
	}
	r := s.reading(fixture(t, "ioreg_t1.txt"), t0.Add(time.Second), macExtra{TotalMem: ram, Processes: parsePS(fixture(t, "ps.txt"))})

	if len(r.GPUs) != 1 {
		t.Fatalf("got %d GPUs", len(r.GPUs))
	}
	g := r.GPUs[0]
	if g.Name != "Apple M5 Pro (20-core GPU)" || g.Vendor != "Apple" || g.UtilizationSource != SourceIOReg {
		t.Errorf("gpu = %+v", g)
	}
	if g.UtilizationPercent != 4 || *g.MemoryUsedBytes != 904495104 || *g.MemoryTotalBytes != ram {
		t.Errorf("util/mem = %v %d %d", g.UtilizationPercent, *g.MemoryUsedBytes, *g.MemoryTotalBytes)
	}
	if g.TemperatureCelsius != nil || g.PowerWatts != nil {
		t.Error("temperature/power must be nil on macOS")
	}
	// Deltas of accumulatedGPUTime between the two captures, over 1 s.
	for pid, wantNs := range map[int]float64{175: 23916583, 489: 16110625, 9000: 1554833, 529: 0} {
		p := findProc(t, r.Processes, pid, 0)
		if p.GPUPercent == nil || !near(*p.GPUPercent, wantNs/1e9*100) {
			t.Errorf("pid %d GPU%% = %v, want %v", pid, p.GPUPercent, wantNs/1e9*100)
		}
		if p.MemoryBytes != nil {
			t.Errorf("pid %d has memory, want nil", pid)
		}
	}
}

func TestIORegUserCommandAndGPUTime(t *testing.T) {
	var s ioregState
	s.reading(fixture(t, "ioreg_t0.txt"), t0, macExtra{})
	r := s.reading(fixture(t, "ioreg_t1.txt"), t0.Add(time.Second), macExtra{Processes: parsePS(fixture(t, "ps.txt"))})
	p := findProc(t, r.Processes, 175, 0)
	if p.User == nil || *p.User != "_windowserver" || !strings.HasSuffix(p.Command, "/WindowServer -daemon") {
		t.Errorf("WindowServer user/command = %v %q", p.User, p.Command)
	}
	// Both of WindowServer's clients, summed: 27231484900624 ns.
	if p.GPUTimeSeconds == nil || !near(*p.GPUTimeSeconds, 27231.484900624) {
		t.Errorf("GPU time = %v", p.GPUTimeSeconds)
	}
	// A pid ps did not list keeps the short name as its command.
	if p := findProc(t, r.Processes, 9001, 0); p.User != nil || p.Command != "ExampleApp2" {
		t.Errorf("unlisted pid = %v %q", p.User, p.Command)
	}
}

func TestParsePS(t *testing.T) {
	info := parsePS(fixture(t, "ps.txt"))
	if got := info[9000]; got.User != "alice" || got.Command != "/Applications/Example App.app/Contents/MacOS/Example App --type=gpu   --flag" {
		t.Errorf("pid 9000 = %+v", got)
	}
	if _, ok := info[0]; ok || len(info) != 4 {
		t.Errorf("parsed %d entries: %+v", len(info), info)
	}
}

func TestParsePowermetricsGPUPower(t *testing.T) {
	w, ok := parsePowermetricsGPUPower(fixture(t, "powermetrics_gpu.txt"))
	if !ok || !near(w, 1.234) {
		t.Errorf("power = %v ok=%v, want 1.234 W", w, ok)
	}
	if _, ok := parsePowermetricsGPUPower("powermetrics must be invoked as the superuser\n"); ok {
		t.Error("error text parsed as a power reading")
	}
}

func TestIORegPowerAndNotesByPrivilege(t *testing.T) {
	notes := func(x macExtra) (Reading, string) {
		var s ioregState
		r := s.reading(fixture(t, "ioreg_t0.txt"), t0, x)
		return r, strings.Join(r.Notes, "\n")
	}
	if r, n := notes(macExtra{}); r.GPUs[0].PowerWatts != nil || !strings.Contains(n, "gputop --sudo") {
		t.Errorf("unprivileged: power %v, notes %q", r.GPUs[0].PowerWatts, n)
	}
	if r, n := notes(macExtra{Privileged: true, PowerWatts: ptr(1.5)}); *r.GPUs[0].PowerWatts != 1.5 || strings.Contains(n, "--sudo") || !strings.Contains(n, "powermetrics' estimate") {
		t.Errorf("root: power %v, notes %q", r.GPUs[0].PowerWatts, n)
	}
	if r, n := notes(macExtra{Privileged: true}); r.GPUs[0].PowerWatts != nil || !strings.Contains(n, "no GPU power reading") {
		t.Errorf("root without a reading: power %v, notes %q", r.GPUs[0].PowerWatts, n)
	}
}

func TestCleanCommand(t *testing.T) {
	if got := cleanCommand("evil\x1b[2Jname\ttab\x00 "); got != "evil [2Jname tab" {
		t.Errorf("cleanCommand = %q", got)
	}
}

func TestIORegNewClientIsNotCountedFromZero(t *testing.T) {
	var s ioregState
	// Baseline without any clients, then the full capture: every client is
	// new, so none of its lifetime GPU time belongs to this interval.
	head, _, _ := strings.Cut(fixture(t, "ioreg_t0.txt"), "\n  +-o ")
	s.reading(head, t0, macExtra{})
	r := s.reading(fixture(t, "ioreg_t1.txt"), t0.Add(time.Second), macExtra{})
	if p := findProc(t, r.Processes, 175, 0); p.GPUPercent == nil || *p.GPUPercent != 0 {
		t.Errorf("new client GPU%% = %v, want 0", p.GPUPercent)
	}
}

func TestIORegEmpty(t *testing.T) {
	var s ioregState
	r := s.reading("", t0, macExtra{})
	if len(r.GPUs) != 0 || len(r.Notes) == 0 {
		t.Errorf("empty input: %+v", r)
	}
}

// --- nvidia-smi ------------------------------------------------------------

func TestParseNvidiaGPUs(t *testing.T) {
	gpus, byUUID := parseNvidiaGPUs(fixture(t, "nvidia_gpus.csv"))
	if len(gpus) != 2 {
		t.Fatalf("got %d GPUs, want 2", len(gpus))
	}
	g := gpus[0]
	if g.Index != 0 || g.Name != "NVIDIA GeForce RTX 4090" || g.Vendor != "NVIDIA" {
		t.Errorf("gpu0 identity = %+v", g)
	}
	if g.UtilizationPercent != 87 || g.UtilizationSource != SourceNvidiaSMI {
		t.Errorf("gpu0 util = %v (%s)", g.UtilizationPercent, g.UtilizationSource)
	}
	if *g.MemoryUsedBytes != 20480<<20 || *g.MemoryTotalBytes != 24564<<20 {
		t.Errorf("gpu0 memory = %d / %d", *g.MemoryUsedBytes, *g.MemoryTotalBytes)
	}
	if *g.TemperatureCelsius != 71 || *g.PowerWatts != 312.45 {
		t.Errorf("gpu0 temp/power = %v %v", *g.TemperatureCelsius, *g.PowerWatts)
	}
	if byUUID["GPU-66666666-7777-8888-9999-000000000000"] != 1 {
		t.Errorf("uuid map = %v", byUUID)
	}
}

func TestParseNvidiaGPUsNotAvailableFields(t *testing.T) {
	gpus, _ := parseNvidiaGPUs(fixture(t, "nvidia_gpus.csv"))
	g := gpus[1]
	if g.UtilizationSource != SourceNone || g.UtilizationPercent != 0 {
		t.Errorf("[N/A] utilisation became %v (%s)", g.UtilizationPercent, g.UtilizationSource)
	}
	if g.TemperatureCelsius != nil || g.PowerWatts != nil {
		t.Error("[N/A] temperature/power must be nil")
	}
	if g.MemoryTotalBytes == nil || *g.MemoryTotalBytes != 15360<<20 {
		t.Error("memory next to [N/A] fields was lost")
	}
}

func TestParseNvidiaApps(t *testing.T) {
	_, byUUID := parseNvidiaGPUs(fixture(t, "nvidia_gpus.csv"))
	procs := parseNvidiaApps(fixture(t, "nvidia_apps.csv"), byUUID)
	if len(procs) != 2 {
		t.Fatalf("got %d processes, want 2", len(procs))
	}
	p := procs[0]
	if p.PID != 4242 || p.Name != "python3" || p.GPUIndex != 0 || *p.MemoryBytes != 18432<<20 || p.GPUPercent != nil {
		t.Errorf("proc0 = %+v", p)
	}
	// Windows path containing a comma, memory [N/A], second GPU.
	p = procs[1]
	if p.PID != 5150 || p.Name != "render.exe" || p.GPUIndex != 1 || p.MemoryBytes != nil {
		t.Errorf("proc1 = %+v", p)
	}
}

func TestParseNvidiaGarbage(t *testing.T) {
	if gpus, _ := parseNvidiaGPUs("NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver.\n"); len(gpus) != 0 {
		t.Errorf("garbage parsed as %+v", gpus)
	}
}

func TestMergeRenumbers(t *testing.T) {
	r := Reading{GPUs: []GPU{{Index: 0}}, Processes: []Process{{PID: 1, GPUIndex: 0}}}
	r.merge(Reading{GPUs: []GPU{{Index: 0}}, Processes: []Process{{PID: 2, GPUIndex: 0}}, Partial: true})
	if r.GPUs[1].Index != 1 || r.Processes[1].GPUIndex != 1 || !r.Partial {
		t.Errorf("merge = %+v", r)
	}
}

// --- Linux sysfs + fdinfo --------------------------------------------------

func drmPair(t *testing.T, dir string, d *DRM) Reading {
	t.Helper()
	base := filepath.Join("testdata", dir)
	d.SysRoot, d.ProcRoot = filepath.Join(base, "t0", "sys"), filepath.Join(base, "t0", "proc")
	d.Collect(t0)
	d.SysRoot, d.ProcRoot = filepath.Join(base, "t1", "sys"), filepath.Join(base, "t1", "proc")
	return d.Collect(t0.Add(time.Second))
}

func TestDRMAmdSysfs(t *testing.T) {
	r := drmPair(t, "linux-amd", &DRM{})
	if len(r.GPUs) != 1 {
		t.Fatalf("got %d GPUs, want 1 (connector entries must be ignored)", len(r.GPUs))
	}
	g := r.GPUs[0]
	if g.Name != "AMD amdgpu [1002:1114]" || g.Vendor != "AMD" {
		t.Errorf("identity = %q %q", g.Name, g.Vendor)
	}
	if g.UtilizationPercent != 80 || g.UtilizationSource != SourceBusyFile {
		t.Errorf("util = %v (%s), want 80 from gpu_busy_percent", g.UtilizationPercent, g.UtilizationSource)
	}
	if *g.MemoryUsedBytes != 35917824 || *g.MemoryTotalBytes != 4294967296 {
		t.Errorf("vram = %d / %d", *g.MemoryUsedBytes, *g.MemoryTotalBytes)
	}
	if *g.SharedMemoryUsedBytes != 6125809664 || *g.SharedMemoryTotalBytes != 14211604480 {
		t.Errorf("gtt = %d / %d", *g.SharedMemoryUsedBytes, *g.SharedMemoryTotalBytes)
	}
	if *g.TemperatureCelsius != 58 || !near(*g.PowerWatts, 33.211) {
		t.Errorf("temp/power = %v %v", *g.TemperatureCelsius, *g.PowerWatts)
	}
	if r.Partial {
		t.Error("fixture is fully readable, partial should be false")
	}
}

func TestDRMAmdProcesses(t *testing.T) {
	r := drmPair(t, "linux-amd", &DRM{})
	if len(r.Processes) != 3 {
		t.Fatalf("got %d processes, want 3: %+v", len(r.Processes), r.Processes)
	}
	// pid 2400 mirrors what a real amdgpu machine showed: memory, but not a
	// single drm-engine-* line. Its GPU % is unknown, not zero; the "cpu"
	// memory region (3 GiB here) is not GPU memory.
	idle := findProc(t, r.Processes, 2400, 0)
	if idle.GPUPercent != nil || idle.GPUTimeSeconds != nil || *idle.MemoryBytes != (5344404+9844)<<10 {
		t.Errorf("pid 2400 = %v %v %d", idle.GPUPercent, idle.GPUTimeSeconds, *idle.MemoryBytes)
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "no engine time for some processes") {
		t.Errorf("notes = %q", r.Notes)
	}
	// Client 41 is visible through two fds of pid 2100: counted once.
	// gfx +0.1 s and compute +0.5 s over 1 s = 60 %.
	p := findProc(t, r.Processes, 2100, 0)
	if p.Name != "llama-server" || !near(*p.GPUPercent, 60) || *p.MemoryBytes != (5242880+8192)<<10 {
		t.Errorf("pid 2100 = %q %v %d", p.Name, *p.GPUPercent, *p.MemoryBytes)
	}
	p = findProc(t, r.Processes, 2200, 0)
	if p.Name != "Xorg" || !near(*p.GPUPercent, 25) || *p.MemoryBytes != (2048+16384)<<10 {
		t.Errorf("pid 2200 = %q %v %d", p.Name, *p.GPUPercent, *p.MemoryBytes)
	}
}

func TestDRMUserCommandAndGPUTime(t *testing.T) {
	names := map[string]string{"1001": "alice", "0": "root"}
	d := &DRM{LookupUser: func(uid string) string { return names[uid] }}
	r := drmPair(t, "linux-amd", d)
	p := findProc(t, r.Processes, 2100, 0)
	if p.User == nil || *p.User != "alice" || p.Command != "/usr/local/bin/llama-server --model model.gguf -ngl 99" {
		t.Errorf("pid 2100 user/command = %v %q", p.User, p.Command)
	}
	// gfx 1.1 s + compute 9.5 s at the second sample.
	if p.GPUTimeSeconds == nil || !near(*p.GPUTimeSeconds, 10.6) {
		t.Errorf("pid 2100 GPU time = %v", p.GPUTimeSeconds)
	}
	// No status/cmdline in the fixture for 2200: short name, unknown user.
	if p := findProc(t, r.Processes, 2200, 0); p.User != nil || p.Command != "Xorg" {
		t.Errorf("pid 2200 = %v %q", p.User, p.Command)
	}
	// Without a lookup function the numeric uid is reported.
	r = drmPair(t, "linux-amd", &DRM{})
	if p := findProc(t, r.Processes, 2100, 0); p.User == nil || *p.User != "1001" {
		t.Errorf("uid fallback = %v", p.User)
	}
}

func TestDRMIntelUtilisationFromFdinfo(t *testing.T) {
	r := drmPair(t, "linux-intel", &DRM{})
	if len(r.GPUs) != 1 {
		t.Fatalf("got %d GPUs", len(r.GPUs))
	}
	g := r.GPUs[0]
	if g.Name != "Intel i915 [8086:7d51]" {
		t.Errorf("name = %q", g.Name)
	}
	// render: 0.1 + 0.3 = 40 %; video: 60 % -> busiest engine wins.
	if !near(g.UtilizationPercent, 60) || g.UtilizationSource != SourceFdinfo {
		t.Errorf("util = %v (%s), want 60 from fdinfo", g.UtilizationPercent, g.UtilizationSource)
	}
	if g.MemoryUsedBytes != nil || g.TemperatureCelsius != nil {
		t.Error("i915 has no sysfs memory or hwmon in this fixture; want nil")
	}
	p := findProc(t, r.Processes, 3100, 0)
	if p.Name != "ffmpeg" || !near(*p.GPUPercent, 70) || *p.MemoryBytes != 204800<<10 {
		t.Errorf("pid 3100 = %q %v %d", p.Name, *p.GPUPercent, *p.MemoryBytes)
	}
	if p := findProc(t, r.Processes, 3200, 0); !near(*p.GPUPercent, 30) {
		t.Errorf("pid 3200 = %v, want 30", *p.GPUPercent)
	}
}

func TestDRMFirstSampleHasNoRates(t *testing.T) {
	d := DRM{SysRoot: "testdata/linux-intel/t0/sys", ProcRoot: "testdata/linux-intel/t0/proc"}
	r := d.Collect(t0)
	if r.GPUs[0].UtilizationSource != SourceNone || r.GPUs[0].UtilizationPercent != 0 {
		t.Errorf("first sample: %+v", r.GPUs[0])
	}
	if findProc(t, r.Processes, 3100, 0).GPUPercent != nil {
		t.Error("first sample must not report a per-process GPU %")
	}
}

// With unreadable processes present the fdinfo sum is only a lower bound, so
// i915 falls back to RC6 residency and the reading is marked partial.
func TestDRMIntelPartialUsesRC6(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	root := t.TempDir()
	for _, sample := range []string{"t0", "t1"} {
		dst := filepath.Join(root, sample)
		if err := os.CopyFS(dst, os.DirFS(filepath.Join("testdata", "linux-intel", sample))); err != nil {
			t.Fatal(err)
		}
		locked := filepath.Join(dst, "proc", "4000", "fdinfo")
		if err := os.MkdirAll(locked, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(locked, 0o700) })
	}
	var d DRM
	d.SysRoot, d.ProcRoot = filepath.Join(root, "t0", "sys"), filepath.Join(root, "t0", "proc")
	d.Collect(t0)
	d.SysRoot, d.ProcRoot = filepath.Join(root, "t1", "sys"), filepath.Join(root, "t1", "proc")
	r := d.Collect(t0.Add(time.Second))

	if !r.Partial {
		t.Fatal("partial = false with an unreadable process")
	}
	// gt0 spent 500 of 1000 ms in RC6, gt1 900: the busier GT is 50 % awake.
	g := r.GPUs[0]
	if !near(g.UtilizationPercent, 50) || g.UtilizationSource != SourceRC6 {
		t.Errorf("util = %v (%s), want 50 from rc6", g.UtilizationPercent, g.UtilizationSource)
	}
	if n := strings.Join(r.Notes, "\n"); !strings.Contains(n, "process list is partial: 1 of 3") || !strings.Contains(n, "gputop --sudo") {
		t.Errorf("notes = %q", r.Notes)
	}
}

func TestDRMSkipVendor(t *testing.T) {
	r := drmPair(t, "linux-amd", &DRM{SkipVendor: vendorAMD})
	if len(r.GPUs) != 0 || len(r.Processes) != 0 {
		t.Errorf("skipped vendor still reported: %+v", r)
	}
}

func TestParseFdinfoXeCycles(t *testing.T) {
	c, ok := parseFdinfo(fixture(t, "fdinfo_xe.txt"))
	if !ok || c.Driver != "xe" || c.ID != "63" || c.PDev != "0000:00:02.0" {
		t.Fatalf("client = %+v ok=%v", c, ok)
	}
	if c.Cycles["rcs"] != [2]uint64{28257900, 7655183225} {
		t.Errorf("rcs cycles = %v", c.Cycles["rcs"])
	}
	if len(c.Engines) != 0 {
		t.Errorf("xe has no drm-engine-* times, got %v", c.Engines)
	}
	// drm-total-cycles-* is not memory; drm-total-gtt is.
	if c.memory() != 4096<<10 {
		t.Errorf("memory = %d, want %d", c.memory(), 4096<<10)
	}
}

func TestParseFdinfoNotDRM(t *testing.T) {
	if _, ok := parseFdinfo("pos:\t0\nflags:\t0100002\nmnt_id:\t27\n"); ok {
		t.Error("ordinary fd parsed as a DRM client")
	}
}

func TestParseFdinfoEngineCapacityIsNotTime(t *testing.T) {
	c, _ := parseFdinfo(fixture(t, "linux-intel/t0/proc/3100/fdinfo/5"))
	if _, found := c.Engines["capacity-video"]; found {
		t.Error("drm-engine-capacity-video treated as an engine")
	}
	if c.Engines["video"] != 7000000000 {
		t.Errorf("video = %d", c.Engines["video"])
	}
}

// --- Windows performance counters ------------------------------------------

func winFixture(t *testing.T) winCounters {
	t.Helper()
	var c winCounters
	for _, line := range strings.Split(fixture(t, "windows_counters.txt"), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 3 || strings.HasPrefix(line, "#") {
			continue
		}
		v, err := strconv.ParseFloat(f[2], 64)
		if err != nil {
			t.Fatalf("bad fixture line %q", line)
		}
		cv := CounterValue{Instance: f[1], Value: v}
		switch f[0] {
		case "engine":
			c.Engine = append(c.Engine, cv)
		case "adapter_mem":
			c.AdapterMem = append(c.AdapterMem, cv)
		case "shared_mem":
			c.SharedMem = append(c.SharedMem, cv)
		case "process_mem":
			c.ProcessMem = append(c.ProcessMem, cv)
		default:
			c.Engine = append(c.Engine, cv) // junk must be ignored by the parser
		}
	}
	return c
}

var winTestAdapters = []winAdapter{
	{LUID: 0xC4CF, Name: "Intel(R) UHD Graphics", VendorID: vendorIntel, DedicatedBytes: 128 << 20, SharedBytes: 8 << 30},
	{LUID: 0x11A2B, Name: "AMD Radeon RX 7900 XTX", VendorID: vendorAMD, DedicatedBytes: 24 << 30},
	{LUID: 0xF00D, Name: "Microsoft Basic Render Driver", VendorID: vendorMicrosoft},
	{LUID: 0xDEAD, Name: "Stale adapter left in the registry", VendorID: vendorNVIDIA},
}

func winNames(pid int) string {
	return map[int]string{1234: "game.exe", 5678: "dwm.exe", 9999: "blender.exe"}[pid]
}

func TestParseWinInstance(t *testing.T) {
	pid, luid, eng, ok := parseWinInstance("pid_1234_luid_0x00000001_0x0000C4CF_phys_0_eng_3_engtype_VideoDecode")
	if !ok || pid != 1234 || luid != 0x10000C4CF || eng != "videodecode" {
		t.Errorf("engine instance = %d %#x %q %v", pid, luid, eng, ok)
	}
	pid, luid, eng, ok = parseWinInstance("luid_0x00000000_0x0000C4CF_phys_0")
	if !ok || pid != -1 || luid != 0xC4CF || eng != "" {
		t.Errorf("adapter instance = %d %#x %q %v", pid, luid, eng, ok)
	}
	if _, _, _, ok := parseWinInstance("_Total"); ok {
		t.Error("_Total parsed as a GPU instance")
	}
}

func TestWinReadingAdapters(t *testing.T) {
	r := winReading(winFixture(t), winTestAdapters, winNames, 0)
	if len(r.GPUs) != 3 {
		t.Fatalf("got %d GPUs, want 3 (basic render driver and stale entry excluded): %+v", len(r.GPUs), r.GPUs)
	}
	// 3D engines sum to 42.75, VideoDecode to 10: busiest engine type.
	g := r.GPUs[0]
	if g.Name != "Intel(R) UHD Graphics" || g.Vendor != "Intel" || !near(g.UtilizationPercent, 42.75) || g.UtilizationSource != SourcePDH {
		t.Errorf("gpu0 = %+v", g)
	}
	if *g.MemoryUsedBytes != 536870912 || *g.MemoryTotalBytes != 128<<20 || *g.SharedMemoryUsedBytes != 1<<30 || *g.SharedMemoryTotalBytes != 8<<30 {
		t.Errorf("gpu0 memory = %d/%d shared %d/%d", *g.MemoryUsedBytes, *g.MemoryTotalBytes, *g.SharedMemoryUsedBytes, *g.SharedMemoryTotalBytes)
	}
	// 80 + 70 on one engine type is capped.
	if g := r.GPUs[1]; g.Vendor != "AMD" || g.UtilizationPercent != 100 || *g.MemoryTotalBytes != 24<<30 || g.SharedMemoryUsedBytes != nil {
		t.Errorf("gpu1 = %+v", g)
	}
	// Adapter unknown to the registry: still reported, with a fallback name.
	if g := r.GPUs[2]; g.Name != "GPU luid 0x100000002" || g.Vendor != "unknown" || g.UtilizationPercent != 55 || g.MemoryTotalBytes != nil {
		t.Errorf("gpu2 = %+v", g)
	}
}

func TestWinReadingProcesses(t *testing.T) {
	r := winReading(winFixture(t), winTestAdapters, winNames, 0)
	if len(r.Processes) != 5 {
		t.Fatalf("got %d processes, want 5 (idle pid 4 and the render-driver client dropped): %+v", len(r.Processes), r.Processes)
	}
	p := findProc(t, r.Processes, 1234, 0)
	if p.Name != "game.exe" || *p.GPUPercent != 30.5 || *p.MemoryBytes != 268435456 {
		t.Errorf("1234@0 = %+v", p)
	}
	if p := findProc(t, r.Processes, 1234, 1); *p.GPUPercent != 80 || *p.MemoryBytes != 0 {
		t.Errorf("1234@1 = %v %d", *p.GPUPercent, *p.MemoryBytes)
	}
	if p := findProc(t, r.Processes, 9999, 1); p.Name != "blender.exe" || *p.MemoryBytes != 6000000000 {
		t.Errorf("9999@1 = %+v", p)
	}
	if p := findProc(t, r.Processes, 777, 2); p.Name != "pid 777" || *p.GPUPercent != 55 {
		t.Errorf("777@2 = %+v", p)
	}
}

func TestWinReadingSkipVendor(t *testing.T) {
	r := winReading(winFixture(t), winTestAdapters, winNames, vendorAMD)
	if len(r.GPUs) != 2 || r.GPUs[1].Name != "GPU luid 0x100000002" {
		t.Errorf("gpus = %+v", r.GPUs)
	}
	for _, p := range r.Processes {
		if p.PID == 9999 {
			t.Error("process on a skipped adapter still listed")
		}
	}
}

func TestWinReadingNoCounters(t *testing.T) {
	r := winReading(winCounters{}, nil, winNames, 0)
	if len(r.GPUs) != 0 || !strings.Contains(strings.Join(r.Notes, "\n"), "no GPU performance counters") {
		t.Errorf("empty counters: %+v", r)
	}
}

func TestVendorName(t *testing.T) {
	for id, want := range map[uint32]string{0x1002: "AMD", 0x8086: "Intel", 0x10de: "NVIDIA", 0: "unknown", 0x1af4: "0x1af4"} {
		if got := vendorName(id); got != want {
			t.Errorf("vendorName(%#x) = %q, want %q", id, got, want)
		}
	}
}

// Real nvidia-smi output from a unified-memory NVIDIA part (DGX Spark, GB10, driver 580), sent by an outside
// tester. Only the GPU UUID and the process path were replaced. memory.used and memory.total are the literal
// string [N/A] while utilization.gpu is a bare 0, so one line holds both shapes.
const gb10GPULine = "0, GPU-00000000-1111-2222-3333-444444444444, NVIDIA GB10, 0, [N/A], [N/A], 36, 9.42\n"
const gb10AppLine = "GPU-00000000-1111-2222-3333-444444444444, 643330, /path/to/venv/bin/python, 170\n"

func TestNvidiaUnifiedMemoryIsExplained(t *testing.T) {
	gpus, byUUID := parseNvidiaGPUs(gb10GPULine)
	if len(gpus) != 1 || gpus[0].Name != "NVIDIA GB10" || gpus[0].MemoryUsedBytes != nil || gpus[0].MemoryTotalBytes != nil {
		t.Fatalf("parsed %+v", gpus)
	}
	g := gpus[0]
	if g.UtilizationPercent != 0 || g.UtilizationSource != SourceNvidiaSMI {
		t.Errorf("a bare 0 is a reading, not a missing one: %v (%s)", g.UtilizationPercent, g.UtilizationSource)
	}
	if g.TemperatureCelsius == nil || *g.TemperatureCelsius != 36 || g.PowerWatts == nil || *g.PowerWatts != 9.42 {
		t.Errorf("temperature/power = %v %v", g.TemperatureCelsius, g.PowerWatts)
	}
	procs := parseNvidiaApps(gb10AppLine, byUUID)
	if len(procs) != 1 || procs[0].PID != 643330 || procs[0].Name != "python" || *procs[0].MemoryBytes != 170<<20 || procs[0].GPUPercent != nil {
		t.Errorf("process = %+v", procs)
	}
	notes := nvidiaMemoryNotes(gpus)
	if len(notes) != 1 || !strings.Contains(notes[0], "NVIDIA GB10") || !strings.Contains(notes[0], "unified memory") {
		t.Errorf("notes = %q", notes)
	}
	with, _ := parseNvidiaGPUs(fixture(t, "nvidia_gpus.csv"))
	if n := nvidiaMemoryNotes(with); len(n) != 0 {
		t.Errorf("GPUs that report memory got notes: %q", n)
	}
}
