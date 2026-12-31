package collect

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Windows performance counter paths (English names; the glue adds them with
// PdhAddEnglishCounter so they work on localised systems).
const (
	winCounterEngine     = `\GPU Engine(*)\Utilization Percentage`
	winCounterAdapterMem = `\GPU Adapter Memory(*)\Dedicated Usage`
	winCounterSharedMem  = `\GPU Adapter Memory(*)\Shared Usage`
	winCounterProcessMem = `\GPU Process Memory(*)\Dedicated Usage`
)

// CounterValue is one instance of a wildcard performance counter.
type CounterValue struct {
	Instance string
	Value    float64
}

// winAdapter describes an adapter as recorded in the registry.
type winAdapter struct {
	LUID           uint64
	Name           string
	VendorID       uint32
	DedicatedBytes uint64
	SharedBytes    uint64
}

// winCounters is one sample of the four counter sets.
type winCounters struct {
	Engine, AdapterMem, SharedMem, ProcessMem []CounterValue
}

// Instance names look like
//
//	pid_1234_luid_0x00000000_0x0000C4CF_phys_0_eng_0_engtype_3D   (GPU Engine)
//	pid_1234_luid_0x00000000_0x0000C4CF_phys_0                    (GPU Process Memory)
//	luid_0x00000000_0x0000C4CF_phys_0                             (GPU Adapter Memory)
var winInstanceRe = regexp.MustCompile(`^(?:pid_(\d+)_)?luid_0x([0-9a-f]+)_0x([0-9a-f]+)_phys_\d+(?:_eng_\d+_engtype_(.+))?$`)

// parseWinInstance splits an instance name. pid is -1 when absent.
func parseWinInstance(s string) (pid int, luid uint64, engType string, ok bool) {
	m := winInstanceRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(s)))
	if m == nil {
		return 0, 0, "", false
	}
	pid = -1
	if m[1] != "" {
		pid, _ = strconv.Atoi(m[1])
	}
	hi, err1 := strconv.ParseUint(m[2], 16, 32)
	lo, err2 := strconv.ParseUint(m[3], 16, 32)
	if err1 != nil || err2 != nil {
		return 0, 0, "", false
	}
	return pid, hi<<32 | lo, m[4], true
}

// maxEngine returns the busiest engine type, capped at 100 %. Engine types
// (3D, VideoDecode, Compute, ...) run in parallel, so they are not summed.
func maxEngine(byType map[string]float64) float64 {
	v := 0.0
	for _, u := range byType {
		v = max(v, u)
	}
	return clamp(v, 0, 100)
}

// winReading builds a Reading from one counter sample. Adapters are the ones
// the counters mention (the registry can hold stale entries); the registry
// supplies names, vendors and memory sizes. skipVendor omits one vendor's
// adapters (NVIDIA when nvidia-smi already reported them).
func winReading(c winCounters, adapters []winAdapter, procName func(pid int) string, skipVendor uint32) Reading {
	byLUID := map[uint64]winAdapter{}
	for _, a := range adapters {
		byLUID[a.LUID] = a
	}

	type procKey struct {
		pid  int
		luid uint64
	}
	adapterUtil := map[uint64]map[string]float64{}
	procUtil := map[procKey]map[string]float64{}
	procMem := map[procKey]uint64{}
	dedicated := map[uint64]uint64{}
	shared := map[uint64]uint64{}
	seen := map[uint64]bool{}

	for _, v := range c.Engine {
		pid, luid, eng, ok := parseWinInstance(v.Instance)
		if !ok || eng == "" {
			continue
		}
		seen[luid] = true
		if adapterUtil[luid] == nil {
			adapterUtil[luid] = map[string]float64{}
		}
		adapterUtil[luid][eng] += v.Value
		if pid >= 0 {
			k := procKey{pid, luid}
			if procUtil[k] == nil {
				procUtil[k] = map[string]float64{}
			}
			procUtil[k][eng] += v.Value
		}
	}
	for _, v := range c.AdapterMem {
		if _, luid, _, ok := parseWinInstance(v.Instance); ok {
			seen[luid] = true
			dedicated[luid] += uint64(max(v.Value, 0))
		}
	}
	for _, v := range c.SharedMem {
		if _, luid, _, ok := parseWinInstance(v.Instance); ok {
			seen[luid] = true
			shared[luid] += uint64(max(v.Value, 0))
		}
	}
	for _, v := range c.ProcessMem {
		if pid, luid, _, ok := parseWinInstance(v.Instance); ok && pid >= 0 {
			procMem[procKey{pid, luid}] += uint64(max(v.Value, 0))
		}
	}

	var luids []uint64
	for luid := range seen {
		vendor := byLUID[luid].VendorID
		// The software rasteriser shows up as an adapter; it is not a GPU.
		if vendor == vendorMicrosoft || (skipVendor != 0 && vendor == skipVendor) {
			continue
		}
		luids = append(luids, luid)
	}
	sort.Slice(luids, func(i, j int) bool { return luids[i] < luids[j] })

	var r Reading
	index := map[uint64]int{}
	for i, luid := range luids {
		index[luid] = i
		a := byLUID[luid]
		g := GPU{
			Index:              i,
			Name:               a.Name,
			Vendor:             vendorName(a.VendorID),
			UtilizationPercent: maxEngine(adapterUtil[luid]),
			UtilizationSource:  SourcePDH,
		}
		if g.Name == "" {
			g.Name = fmt.Sprintf("GPU luid 0x%x", luid)
		}
		if v, ok := dedicated[luid]; ok {
			g.MemoryUsedBytes = ptr(v)
		}
		if v, ok := shared[luid]; ok {
			g.SharedMemoryUsedBytes = ptr(v)
		}
		if a.DedicatedBytes > 0 {
			g.MemoryTotalBytes = ptr(a.DedicatedBytes)
		}
		if a.SharedBytes > 0 {
			g.SharedMemoryTotalBytes = ptr(a.SharedBytes)
		}
		r.GPUs = append(r.GPUs, g)
	}

	// Every process that holds a GPU handle has counter instances; list only
	// those doing something.
	keys := map[procKey]bool{}
	for k := range procUtil {
		keys[k] = true
	}
	for k := range procMem {
		keys[k] = true
	}
	for k := range keys {
		idx, ok := index[k.luid]
		pct := maxEngine(procUtil[k])
		if !ok || (pct == 0 && procMem[k] == 0) {
			continue
		}
		name := procName(k.pid)
		if name == "" {
			name = "pid " + strconv.Itoa(k.pid)
		}
		r.Processes = append(r.Processes, Process{
			PID: k.pid, Name: name, GPUIndex: idx,
			GPUPercent: ptr(pct), MemoryBytes: ptr(procMem[k]),
		})
	}
	sort.Slice(r.Processes, func(i, j int) bool {
		a, b := r.Processes[i], r.Processes[j]
		if a.PID != b.PID {
			return a.PID < b.PID
		}
		return a.GPUIndex < b.GPUIndex
	})
	if len(seen) == 0 {
		r.Notes = append(r.Notes, "no GPU performance counters found (the GPU Engine counters need Windows 10 1709 or later and a WDDM 2.x driver)")
	}
	r.Notes = append(r.Notes, "temperature and power are not available from Windows performance counters")
	return r
}
