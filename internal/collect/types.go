// Package collect reads GPU utilisation, memory and per-process usage from
// whatever the current platform offers without elevated privileges.
//
// Parsers live in files without build tags so they are tested on every OS;
// only the "where do I read from" glue (collect_<os>.go) is platform-specific.
package collect

import (
	"fmt"
	"strings"
)

// GPU is one graphics adapter at one instant. Pointer fields are null in
// JSON when the platform cannot supply the value.
type GPU struct {
	Index                  int      `json:"index"`
	Name                   string   `json:"name"`
	Vendor                 string   `json:"vendor"`
	UtilizationPercent     float64  `json:"utilization_percent"`
	UtilizationSource      string   `json:"utilization_source"`
	MemoryUsedBytes        *uint64  `json:"memory_used_bytes"`
	MemoryTotalBytes       *uint64  `json:"memory_total_bytes"`
	SharedMemoryUsedBytes  *uint64  `json:"shared_memory_used_bytes"`
	SharedMemoryTotalBytes *uint64  `json:"shared_memory_total_bytes"`
	TemperatureCelsius     *float64 `json:"temperature_celsius"`
	PowerWatts             *float64 `json:"power_watts"`
}

// Process is one process's use of one GPU.
type Process struct {
	PID         int      `json:"pid"`
	Name        string   `json:"name"`
	GPUIndex    int      `json:"gpu_index"`
	GPUPercent  *float64 `json:"gpu_percent"`
	MemoryBytes *uint64  `json:"memory_bytes"`
	// User is the owning user name (or numeric id), null when the platform
	// does not give it without extra privileges.
	User *string `json:"user"`
	// Command is the full command line where available, otherwise Name.
	Command string `json:"command"`
	// GPUTimeSeconds is the GPU time the process's current clients have
	// accumulated since they opened the device, null when unknown.
	GPUTimeSeconds *float64 `json:"gpu_time_seconds"`
}

// procInfo is what the OS says about a process besides its GPU use.
type procInfo struct {
	User    string
	Command string
}

// SudoHint is appended to notes about data that root would complete.
const SudoHint = "run `gputop --sudo` to see every process"

// describe fills User and Command from info, falling back to the short name.
func describe(procs []Process, info func(pid int) (procInfo, bool)) {
	for i := range procs {
		p := &procs[i]
		if pi, ok := info(p.PID); ok {
			if pi.User != "" {
				p.User = ptr(pi.User)
			}
			if pi.Command != "" {
				p.Command = pi.Command
			}
		}
		if p.Command == "" {
			p.Command = p.Name
		}
	}
}

// cleanCommand makes a command line safe to print: control characters (a
// process chooses its own argv, escape sequences included) become spaces.
func cleanCommand(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s))
}

// Reading is everything one sample produced.
type Reading struct {
	GPUs      []GPU
	Processes []Process
	// Partial is true when some processes could not be inspected (typically
	// other users' processes when not running as root).
	Partial bool
	// Notes are human-readable statements of what is unavailable or estimated.
	Notes []string
}

// Utilisation sources, reported per GPU so a reader knows how far to trust it.
const (
	SourceIOReg     = "ioreg"            // macOS IOAccelerator PerformanceStatistics
	SourceNvidiaSMI = "nvidia-smi"       // nvidia-smi utilization.gpu
	SourceBusyFile  = "gpu_busy_percent" // amdgpu sysfs
	SourceFdinfo    = "fdinfo"           // DRM fdinfo engine time of visible processes
	SourceRC6       = "rc6"              // i915: time not spent in the RC6 idle state
	SourcePDH       = "pdh"              // Windows "GPU Engine" performance counters
	SourceNone      = "none"
)

// PCI vendor ids. This is deliberately not a PCI database.
const (
	vendorAMD       = 0x1002
	vendorIntel     = 0x8086
	vendorNVIDIA    = 0x10de
	vendorMicrosoft = 0x1414
)

func vendorName(id uint32) string {
	switch id {
	case vendorAMD:
		return "AMD"
	case vendorIntel:
		return "Intel"
	case vendorNVIDIA:
		return "NVIDIA"
	case vendorMicrosoft:
		return "Microsoft"
	case 0x106b:
		return "Apple"
	case 0x5143, 0x4d4f4351:
		return "Qualcomm"
	case 0:
		return "unknown"
	}
	return fmt.Sprintf("0x%04x", id)
}

func ptr[T any](v T) *T { return &v }

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
