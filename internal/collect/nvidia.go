package collect

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	nvidiaGPUQuery  = "index,uuid,name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw"
	nvidiaAppQuery  = "gpu_uuid,pid,process_name,used_memory"
	nvidiaFormat    = "--format=csv,noheader,nounits"
	nvidiaTimeout   = 5 * time.Second
	bytesPerMiB     = 1 << 20
	nvidiaGPUFields = 8
)

// nvidiaNum parses one CSV cell; "[N/A]", "[Not Supported]" and friends are
// reported as absent rather than zero.
func nvidiaNum(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v, err == nil
}

// parseNvidiaGPUs parses `nvidia-smi --query-gpu=<nvidiaGPUQuery>` output and
// returns the GPUs plus a uuid -> index map for attributing processes.
func parseNvidiaGPUs(csv string) ([]GPU, map[string]int) {
	var gpus []GPU
	byUUID := map[string]int{}
	for _, line := range strings.Split(csv, "\n") {
		f := strings.Split(line, ",")
		if len(f) < nvidiaGPUFields {
			continue
		}
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		idx, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		// A name containing commas would shift the columns: the last five
		// are numeric, so take them from the right.
		n := len(f)
		g := GPU{
			Index:             idx,
			Name:              strings.Join(f[2:n-5], ","),
			Vendor:            "NVIDIA",
			UtilizationSource: SourceNone,
		}
		if v, ok := nvidiaNum(f[n-5]); ok {
			g.UtilizationPercent = clamp(v, 0, 100)
			g.UtilizationSource = SourceNvidiaSMI
		}
		if v, ok := nvidiaNum(f[n-4]); ok {
			g.MemoryUsedBytes = ptr(uint64(v * bytesPerMiB))
		}
		if v, ok := nvidiaNum(f[n-3]); ok {
			g.MemoryTotalBytes = ptr(uint64(v * bytesPerMiB))
		}
		if v, ok := nvidiaNum(f[n-2]); ok {
			g.TemperatureCelsius = ptr(v)
		}
		if v, ok := nvidiaNum(f[n-1]); ok {
			g.PowerWatts = ptr(v)
		}
		byUUID[f[1]] = idx
		gpus = append(gpus, g)
	}
	return gpus, byUUID
}

// parseNvidiaApps parses `nvidia-smi --query-compute-apps=<nvidiaAppQuery>`.
// nvidia-smi gives memory per process but no per-process utilisation, so
// GPUPercent stays nil.
func parseNvidiaApps(csv string, byUUID map[string]int) []Process {
	var procs []Process
	for _, line := range strings.Split(csv, "\n") {
		f := strings.Split(line, ",")
		if len(f) < 4 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(f[1]))
		if err != nil {
			continue
		}
		// The process name is a path and may itself contain commas.
		name := strings.TrimSpace(strings.Join(f[2:len(f)-1], ","))
		if i := strings.LastIndexAny(name, `/\`); i >= 0 {
			name = name[i+1:]
		}
		p := Process{PID: pid, Name: name, GPUIndex: byUUID[strings.TrimSpace(f[0])]}
		if v, ok := nvidiaNum(f[len(f)-1]); ok {
			p.MemoryBytes = ptr(uint64(v * bytesPerMiB))
		}
		procs = append(procs, p)
	}
	return procs
}

// nvidiaReading runs nvidia-smi if it is on PATH. ok is false when it is
// absent or fails, in which case the caller falls back to other sources.
func nvidiaReading() (r Reading, ok bool) {
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return r, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), nvidiaTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--query-gpu="+nvidiaGPUQuery, nvidiaFormat).Output()
	if err != nil {
		return Reading{Notes: []string{"nvidia-smi is installed but failed: " + err.Error()}}, false
	}
	gpus, byUUID := parseNvidiaGPUs(string(out))
	r.GPUs = gpus
	if apps, err := exec.CommandContext(ctx, path, "--query-compute-apps="+nvidiaAppQuery, nvidiaFormat).Output(); err == nil {
		r.Processes = parseNvidiaApps(string(apps), byUUID)
	}
	r.Notes = append(r.Notes, nvidiaMemoryNotes(gpus)...)
	if len(gpus) > 0 {
		r.Notes = append(r.Notes, "nvidia-smi reports per-process memory for compute apps only, and no per-process GPU %")
	}
	return r, len(gpus) > 0
}

// nvidiaMemoryNotes explains a GPU with no memory figures. Unified-memory
// parts (DGX Spark, Jetson, Grace Hopper) answer [N/A] for memory.used and
// memory.total; without a note the missing memory line reads like a bug.
// GPUs are named, not numbered: merge may renumber them.
func nvidiaMemoryNotes(gpus []GPU) []string {
	var notes []string
	for _, g := range gpus {
		if g.MemoryUsedBytes == nil && g.MemoryTotalBytes == nil {
			notes = append(notes, g.Name+": GPU memory is not reported by the driver (normal where the GPU shares unified memory with the CPU); per-process memory is still listed")
		}
	}
	return notes
}

// merge appends other's GPUs after r's, renumbering them and their processes.
func (r *Reading) merge(other Reading) {
	base := len(r.GPUs)
	for _, g := range other.GPUs {
		g.Index += base
		r.GPUs = append(r.GPUs, g)
	}
	for _, p := range other.Processes {
		p.GPUIndex += base
		r.Processes = append(r.Processes, p)
	}
	r.Partial = r.Partial || other.Partial
	r.Notes = append(r.Notes, other.Notes...)
}
