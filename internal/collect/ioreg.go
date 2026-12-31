package collect

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ioAccel is one IOAccelerator node from `ioreg -r -w 0 -c IOAccelerator -l`.
type ioAccel struct {
	Class   string
	Model   string
	Cores   int
	Util    float64
	HasUtil bool
	InUse   uint64
	HasMem  bool
	Clients []ioClient
}

// ioClient is a user client (one per open connection to the accelerator).
type ioClient struct {
	ID        string // registry entry id, stable for the life of the connection
	PID       int
	Name      string
	GPUTimeNs uint64 // sum of accumulatedGPUTime over the client's command queues
}

var (
	ioNodeRe    = regexp.MustCompile(`\+-o (\S+)\s+<class [^,>]+, id (0x[0-9a-fA-F]+)`)
	ioPropRe    = regexp.MustCompile(`^[\s|]*"([^"]+)" = (.*)$`)
	ioCreatorRe = regexp.MustCompile(`^"pid (\d+), (.*)"$`)
	ioGPUTimeRe = regexp.MustCompile(`"accumulatedGPUTime"=(\d+)`)
)

// ioStat pulls one integer out of the single-line PerformanceStatistics dict.
func ioStat(dict, key string) (uint64, bool) {
	i := strings.Index(dict, `"`+key+`"=`)
	if i < 0 {
		return 0, false
	}
	rest := dict[i+len(key)+3:]
	end := strings.IndexAny(rest, ",}")
	if end < 0 {
		end = len(rest)
	}
	v, err := strconv.ParseUint(strings.TrimSpace(rest[:end]), 10, 64)
	return v, err == nil
}

// parseIOReg turns ioreg's text tree into accelerators and their clients.
// Nodes at depth 0 are accelerators; anything nested is treated as a client
// and kept only if it names its creating process.
func parseIOReg(out string) []ioAccel {
	var accels []ioAccel
	var client *ioClient // nil while reading the accelerator's own properties
	flush := func() {
		if client != nil && client.PID > 0 && len(accels) > 0 {
			a := &accels[len(accels)-1]
			a.Clients = append(a.Clients, *client)
		}
		client = nil
	}
	for _, line := range strings.Split(out, "\n") {
		if m := ioNodeRe.FindStringSubmatch(line); m != nil {
			flush()
			if strings.HasPrefix(line, "+-o") {
				accels = append(accels, ioAccel{Class: m[1]})
			} else {
				client = &ioClient{ID: m[2]}
			}
			continue
		}
		m := ioPropRe.FindStringSubmatch(line)
		if m == nil || len(accels) == 0 {
			continue
		}
		key, val := m[1], m[2]
		a := &accels[len(accels)-1]
		if client != nil {
			switch key {
			case "IOUserClientCreator":
				if c := ioCreatorRe.FindStringSubmatch(val); c != nil {
					client.PID, _ = strconv.Atoi(c[1])
					client.Name = strings.TrimSpace(c[2])
				}
			case "AppUsage":
				for _, t := range ioGPUTimeRe.FindAllStringSubmatch(val, -1) {
					ns, _ := strconv.ParseUint(t[1], 10, 64)
					client.GPUTimeNs += ns
				}
			}
			continue
		}
		switch key {
		case "model":
			a.Model = strings.Trim(val, `<>"`)
		case "gpu-core-count":
			a.Cores, _ = strconv.Atoi(val)
		case "PerformanceStatistics":
			if v, ok := ioStat(val, "Device Utilization %"); ok {
				a.Util, a.HasUtil = float64(v), true
			}
			if v, ok := ioStat(val, "In use system memory"); ok {
				a.InUse, a.HasMem = v, true
			}
		}
	}
	flush()
	return accels
}

// ioregState turns successive ioreg outputs into Readings; per-process GPU %
// is the growth of each client's accumulated GPU time over wall-clock time.
type ioregState struct {
	prevT  time.Time
	prevNs map[string]uint64 // client registry id -> accumulated GPU ns
}

func (s *ioregState) reading(out string, now time.Time, totalMem uint64) Reading {
	accels := parseIOReg(out)
	var r Reading
	dt := now.Sub(s.prevT).Seconds()
	haveDelta := !s.prevT.IsZero() && dt > 0
	cur := map[string]uint64{}

	for idx, a := range accels {
		g := GPU{Index: idx, Name: a.Model, Vendor: "unknown", UtilizationSource: SourceNone}
		if g.Name == "" {
			g.Name = a.Class
		}
		if strings.HasPrefix(a.Class, "AGX") || strings.HasPrefix(g.Name, "Apple") {
			g.Vendor = "Apple"
		}
		if a.Cores > 0 {
			g.Name += " (" + strconv.Itoa(a.Cores) + "-core GPU)"
		}
		if a.HasUtil {
			g.UtilizationPercent = clamp(a.Util, 0, 100)
			g.UtilizationSource = SourceIOReg
		}
		if a.HasMem {
			g.MemoryUsedBytes = ptr(a.InUse)
		}
		if totalMem > 0 {
			g.MemoryTotalBytes = ptr(totalMem)
		}
		r.GPUs = append(r.GPUs, g)

		// One process usually holds several clients: add them up per pid.
		type agg struct {
			name string
			ns   float64
		}
		perPID := map[int]*agg{}
		var order []int
		for _, c := range a.Clients {
			cur[c.ID] = c.GPUTimeNs
			p := perPID[c.PID]
			if p == nil {
				p = &agg{name: c.Name}
				perPID[c.PID] = p
				order = append(order, c.PID)
			}
			// A client first seen this sample has no baseline, so its
			// lifetime total must not be counted as this interval's work.
			if prev, ok := s.prevNs[c.ID]; ok && c.GPUTimeNs >= prev {
				p.ns += float64(c.GPUTimeNs - prev)
			}
		}
		for _, pid := range order {
			p := perPID[pid]
			proc := Process{PID: pid, Name: p.name, GPUIndex: idx}
			if haveDelta {
				proc.GPUPercent = ptr(clamp(p.ns/(dt*1e9)*100, 0, 100))
			}
			r.Processes = append(r.Processes, proc)
		}
	}
	s.prevT, s.prevNs = now, cur

	if len(accels) == 0 {
		r.Notes = append(r.Notes, "no IOAccelerator found in the I/O registry")
	} else {
		r.Notes = append(r.Notes,
			"per-process GPU % is an estimate from accumulated GPU time in the I/O registry; per-process GPU memory is not available on macOS",
			"temperature and power need root (powermetrics) on macOS and are not reported",
			"memory total is system RAM: Apple silicon GPUs share unified memory")
	}
	return r
}
