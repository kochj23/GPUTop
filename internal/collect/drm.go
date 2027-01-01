package collect

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DRM reads Linux GPUs from sysfs (/sys/class/drm) and per-process usage from
// the DRM fdinfo interface (/proc/<pid>/fdinfo/<fd>). The roots are fields so
// tests can point them at fixture directories; nothing here is Linux-only Go.
type DRM struct {
	SysRoot  string // normally "/sys"
	ProcRoot string // normally "/proc"
	// SkipVendor omits cards of one PCI vendor (NVIDIA when nvidia-smi
	// already reported them). Zero skips nothing.
	SkipVendor uint32
	// LookupUser turns a numeric uid into a name; nil leaves the number.
	LookupUser func(uid string) string

	prevT      time.Time
	prevEngine map[string]uint64    // pdev|client|engine -> busy ns
	prevCycles map[string][2]uint64 // pdev|client|engine -> busy, total cycles (xe)
	prevRC6    map[string]uint64    // "card0/gt0" -> rc6 residency ms
}

// drmClient is one DRM client (an open file description on a GPU device).
type drmClient struct {
	PID     int
	Driver  string
	PDev    string
	ID      string
	Engines map[string]uint64    // engine -> cumulative busy ns
	Cycles  map[string][2]uint64 // engine -> cumulative busy/total cycles
	MemTot  uint64               // sum of drm-total-* (bytes)
	MemMem  uint64               // sum of drm-memory-* (bytes), older drivers
	raw     string               // the fdinfo text, for Dump
}

func (c drmClient) memory() uint64 {
	if c.MemTot > 0 {
		return c.MemTot
	}
	return c.MemMem
}

// parseFdinfo parses one fdinfo file. ok is false for fds that are not DRM
// clients.
func parseFdinfo(text string) (c drmClient, ok bool) {
	c.Engines = map[string]uint64{}
	c.Cycles = map[string][2]uint64{}
	c.raw = text
	for _, line := range strings.Split(text, "\n") {
		key, val, found := strings.Cut(line, ":")
		if !found || !strings.HasPrefix(key, "drm-") {
			continue
		}
		f := strings.Fields(val)
		if len(f) == 0 {
			continue
		}
		num, numErr := strconv.ParseUint(f[0], 10, 64)
		switch {
		case key == "drm-driver":
			c.Driver = f[0]
		case key == "drm-pdev":
			c.PDev = f[0]
		case key == "drm-client-id":
			c.ID = f[0]
		case numErr != nil:
			// every remaining key we use is numeric
		case strings.HasPrefix(key, "drm-engine-capacity-"):
			// number of engine instances, not a time
		case strings.HasPrefix(key, "drm-engine-"):
			c.Engines[strings.TrimPrefix(key, "drm-engine-")] = num
		case strings.HasPrefix(key, "drm-total-cycles-"):
			e := strings.TrimPrefix(key, "drm-total-cycles-")
			c.Cycles[e] = [2]uint64{c.Cycles[e][0], num}
		case strings.HasPrefix(key, "drm-cycles-"):
			e := strings.TrimPrefix(key, "drm-cycles-")
			c.Cycles[e] = [2]uint64{num, c.Cycles[e][1]}
		case key == "drm-total-cpu" || key == "drm-memory-cpu":
			// amdgpu's "cpu" region is buffers currently in plain system
			// memory, not mapped for the GPU; counting it made one process
			// appear to hold more than the whole GPU had in use.
		case strings.HasPrefix(key, "drm-total-"):
			c.MemTot += num * fdinfoUnit(f)
		case strings.HasPrefix(key, "drm-memory-"):
			c.MemMem += num * fdinfoUnit(f)
		}
	}
	return c, c.Driver != "" && c.ID != ""
}

func fdinfoUnit(f []string) uint64 {
	if len(f) < 2 {
		return 1
	}
	switch f[1] {
	case "KiB":
		return 1 << 10
	case "MiB":
		return 1 << 20
	case "GiB":
		return 1 << 30
	}
	return 1
}

// scanClients walks ProcRoot for DRM clients, deduplicated by
// (device, drm-client-id): the same client is often visible through several
// fds and, after fd passing, several pids. unreadable counts processes whose
// fdinfo the current user may not read.
func (d *DRM) scanClients() (clients []drmClient, unreadable, total int) {
	entries, _ := os.ReadDir(d.ProcRoot)
	seen := map[string]bool{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		total++
		dir := filepath.Join(d.ProcRoot, e.Name())
		fds, err := os.ReadDir(filepath.Join(dir, "fdinfo"))
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				unreadable++
			}
			continue
		}
		for _, fd := range fds {
			// Cheap filter on a real /proc: only DRM device nodes can be DRM
			// clients. Fixture trees have no fd/ links, so a failed readlink
			// means "cannot tell, read the fdinfo".
			if target, err := os.Readlink(filepath.Join(dir, "fd", fd.Name())); err == nil && !strings.HasPrefix(target, "/dev/dri/") {
				continue
			}
			text, err := os.ReadFile(filepath.Join(dir, "fdinfo", fd.Name()))
			if err != nil {
				continue
			}
			c, ok := parseFdinfo(string(text))
			if !ok || seen[c.PDev+"|"+c.ID] {
				continue
			}
			seen[c.PDev+"|"+c.ID] = true
			c.PID = pid
			clients = append(clients, c)
		}
	}
	return clients, unreadable, total
}

// Dump writes the raw drm-* fdinfo lines of every visible DRM client, for
// bug reports: it shows exactly what the driver exposes on this kernel.
func (d *DRM) Dump(w io.Writer) {
	clients, unreadable, total := d.scanClients()
	fmt.Fprintf(w, "%d DRM clients visible; %d of %d processes not readable\n", len(clients), unreadable, total)
	for _, c := range clients {
		comm, _ := readTrim(filepath.Join(d.ProcRoot, strconv.Itoa(c.PID), "comm"))
		fmt.Fprintf(w, "\npid %d (%s)\n", c.PID, comm)
		for _, line := range strings.Split(c.raw, "\n") {
			if strings.HasPrefix(line, "drm-") || strings.HasPrefix(line, "amd-") {
				fmt.Fprintln(w, "  "+line)
			}
		}
	}
}

func readTrim(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func readUint(path string) (uint64, bool) {
	s, ok := readTrim(path)
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 0, 64)
	return v, err == nil
}

func readUintPtr(path string) *uint64 {
	if v, ok := readUint(path); ok {
		return &v
	}
	return nil
}

// readScaled reads the first matching file and divides by scale (hwmon
// reports millidegrees and microwatts).
func readScaled(scale float64, patterns ...string) *float64 {
	for _, p := range patterns {
		matches, _ := filepath.Glob(p)
		for _, m := range matches {
			if v, ok := readUint(m); ok {
				return ptr(float64(v) / scale)
			}
		}
	}
	return nil
}

var cardRe = regexp.MustCompile(`^card(\d+)$`)

// cardDirs lists SysRoot/class/drm/cardN (not the cardN-<connector> entries)
// in numeric order.
func (d *DRM) cardDirs() []string {
	entries, _ := os.ReadDir(filepath.Join(d.SysRoot, "class", "drm"))
	type card struct {
		n    int
		path string
	}
	var cards []card
	for _, e := range entries {
		if m := cardRe.FindStringSubmatch(e.Name()); m != nil {
			n, _ := strconv.Atoi(m[1])
			cards = append(cards, card{n, filepath.Join(d.SysRoot, "class", "drm", e.Name())})
		}
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].n < cards[j].n })
	paths := make([]string, len(cards))
	for i, c := range cards {
		paths[i] = c.path
	}
	return paths
}

// Collect takes one sample. Rates (fdinfo engine time, RC6 residency) are
// measured against the previous call, so the first call reports zeros for them.
func (d *DRM) Collect(now time.Time) Reading {
	var r Reading
	dt := now.Sub(d.prevT).Seconds()
	haveDelta := !d.prevT.IsZero() && dt > 0

	clients, unreadable, total := d.scanClients()
	r.Partial = unreadable > 0

	// busy[client index][engine] = fraction of the interval the engine spent
	// on this client.
	curEngine := map[string]uint64{}
	curCycles := map[string][2]uint64{}
	busy := make([]map[string]float64, len(clients))
	for i, c := range clients {
		busy[i] = map[string]float64{}
		for eng, ns := range c.Engines {
			key := c.PDev + "|" + c.ID + "|" + eng
			curEngine[key] = ns
			if prev, ok := d.prevEngine[key]; ok && haveDelta && ns >= prev {
				busy[i][eng] = float64(ns-prev) / (dt * 1e9)
			}
		}
		for eng, cy := range c.Cycles {
			key := c.PDev + "|" + c.ID + "|" + eng
			curCycles[key] = cy
			if prev, ok := d.prevCycles[key]; ok && cy[0] >= prev[0] && cy[1] > prev[1] {
				busy[i][eng] = float64(cy[0]-prev[0]) / float64(cy[1]-prev[1])
			}
		}
	}

	curRC6 := map[string]uint64{}
	noEngineTime := false
	for _, card := range d.cardDirs() {
		dev := filepath.Join(card, "device")
		vendor64, _ := readUint(filepath.Join(dev, "vendor"))
		vendor := uint32(vendor64)
		if d.SkipVendor != 0 && vendor == d.SkipVendor {
			continue
		}
		device, _ := readUint(filepath.Join(dev, "device"))
		var driver, slot string
		if uevent, ok := readTrim(filepath.Join(dev, "uevent")); ok {
			for _, line := range strings.Split(uevent, "\n") {
				if v, found := strings.CutPrefix(line, "DRIVER="); found {
					driver = v
				}
				if v, found := strings.CutPrefix(line, "PCI_SLOT_NAME="); found {
					slot = v
				}
			}
		}
		if vendor == 0 && driver == "" {
			continue // not a GPU we can say anything about
		}

		idx := len(r.GPUs)
		g := GPU{Index: idx, Vendor: vendorName(vendor), UtilizationSource: SourceNone}
		// No PCI database is shipped: the name is vendor, driver and ids.
		g.Name = strings.TrimSpace(fmt.Sprintf("%s %s", g.Vendor, driver))
		if vendor != 0 {
			g.Name += fmt.Sprintf(" [%04x:%04x]", vendor, device)
		}

		// Whole-GPU utilisation from the processes we can see: per engine,
		// the sum over clients (capped at 100 %), then the busiest engine.
		engineSum := map[string]float64{}
		type agg struct {
			busy, mem float64
			ns        uint64
			hasTime   bool // some client reports cumulative engine time
			hasBusy   bool // some client reports engine time or cycles at all
		}
		perPID := map[int]*agg{}
		var order []int
		for i, c := range clients {
			if slot == "" || c.PDev != slot {
				continue
			}
			p := perPID[c.PID]
			if p == nil {
				p = &agg{}
				perPID[c.PID] = p
				order = append(order, c.PID)
			}
			p.mem += float64(c.memory())
			p.hasBusy = p.hasBusy || len(c.Engines) > 0 || len(c.Cycles) > 0
			for _, ns := range c.Engines {
				p.ns += ns
				p.hasTime = true
			}
			for eng, b := range busy[i] {
				engineSum[eng] += b
				p.busy += b
			}
		}
		fdinfoUtil := 0.0
		for _, b := range engineSum {
			fdinfoUtil = max(fdinfoUtil, clamp(b, 0, 1))
		}

		// i915: fraction of the interval not spent in RC6, per GT.
		rc6Util, haveRC6 := 0.0, false
		gts, _ := filepath.Glob(filepath.Join(card, "gt", "gt*", "rc6_residency_ms"))
		for _, gt := range gts {
			ms, ok := readUint(gt)
			if !ok {
				continue
			}
			key := filepath.Base(card) + "/" + filepath.Base(filepath.Dir(gt))
			curRC6[key] = ms
			if prev, ok := d.prevRC6[key]; ok && haveDelta && ms >= prev {
				haveRC6 = true
				rc6Util = max(rc6Util, clamp(1-float64(ms-prev)/(dt*1000), 0, 1))
			}
		}

		switch busyFile, ok := readUint(filepath.Join(dev, "gpu_busy_percent")); {
		case ok:
			g.UtilizationPercent = clamp(float64(busyFile), 0, 100)
			g.UtilizationSource = SourceBusyFile
		case r.Partial && haveRC6:
			// Other users' clients are invisible, so their engine time is
			// missing from the fdinfo sum; RC6 residency covers the whole GPU.
			g.UtilizationPercent = rc6Util * 100
			g.UtilizationSource = SourceRC6
			r.Notes = append(r.Notes, fmt.Sprintf("GPU %d utilisation is the time not spent in RC6 idle (an upper bound on busy time) because other users' processes are not readable; as root it is measured from engine time", idx))
		case haveDelta && slot != "":
			g.UtilizationPercent = fdinfoUtil * 100
			g.UtilizationSource = SourceFdinfo
			if r.Partial {
				r.Notes = append(r.Notes, fmt.Sprintf("GPU %d utilisation is summed from visible processes only (a lower bound)", idx))
			}
		}

		g.MemoryUsedBytes = readUintPtr(filepath.Join(dev, "mem_info_vram_used"))
		g.MemoryTotalBytes = readUintPtr(filepath.Join(dev, "mem_info_vram_total"))
		g.SharedMemoryUsedBytes = readUintPtr(filepath.Join(dev, "mem_info_gtt_used"))
		g.SharedMemoryTotalBytes = readUintPtr(filepath.Join(dev, "mem_info_gtt_total"))
		hwmon := filepath.Join(dev, "hwmon", "hwmon*")
		g.TemperatureCelsius = readScaled(1000, filepath.Join(hwmon, "temp1_input"))
		g.PowerWatts = readScaled(1e6, filepath.Join(hwmon, "power1_average"), filepath.Join(hwmon, "power1_input"))
		r.GPUs = append(r.GPUs, g)

		for _, pid := range order {
			p := perPID[pid]
			name, _ := readTrim(filepath.Join(d.ProcRoot, strconv.Itoa(pid), "comm"))
			proc := Process{PID: pid, Name: name, GPUIndex: idx, MemoryBytes: ptr(uint64(p.mem))}
			// A client without any engine keys is "unknown", not "idle":
			// amdgpu on recent kernels lists a process's memory but no
			// engine time at all for some workloads.
			if haveDelta && p.hasBusy {
				proc.GPUPercent = ptr(clamp(p.busy*100, 0, 100))
			} else if haveDelta {
				noEngineTime = true
			}
			if p.hasTime {
				proc.GPUTimeSeconds = ptr(float64(p.ns) / 1e9)
			}
			r.Processes = append(r.Processes, proc)
		}
	}
	d.prevT, d.prevEngine, d.prevCycles, d.prevRC6 = now, curEngine, curCycles, curRC6

	if noEngineTime {
		r.Notes = append(r.Notes, "the driver reports no engine time for some processes, so their GPU % is unknown (shown as n/a), not zero")
	}
	if r.Partial {
		r.Notes = append(r.Notes, fmt.Sprintf("process list is partial: %d of %d processes are not readable by the current user; %s", unreadable, total, SudoHint))
	}
	describe(r.Processes, d.ProcInfo)
	return r
}

// ProcInfo reads a process's owner and command line from ProcRoot. Both are
// world-readable for every process, so this needs no privileges.
func (d *DRM) ProcInfo(pid int) (procInfo, bool) {
	dir := filepath.Join(d.ProcRoot, strconv.Itoa(pid))
	var pi procInfo
	if status, ok := readTrim(filepath.Join(dir, "status")); ok {
		for _, line := range strings.Split(status, "\n") {
			// "Uid:\treal\teffective\tsaved\tfs": the effective uid owns the work.
			if rest, found := strings.CutPrefix(line, "Uid:"); found {
				if f := strings.Fields(rest); len(f) >= 2 {
					pi.User = f[1]
					if d.LookupUser != nil {
						pi.User = d.LookupUser(f[1])
					}
				}
				break
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil {
		pi.Command = cleanCommand(strings.ReplaceAll(strings.TrimRight(string(raw), "\x00"), "\x00", " "))
	}
	return pi, pi.User != "" || pi.Command != ""
}
