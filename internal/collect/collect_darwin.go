package collect

import (
	"context"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

const ioregTimeout = 5 * time.Second

// Collector samples the GPUs of this machine. Rates are measured against the
// previous Collect call, so call it once to prime before trusting the output.
type Collector struct {
	state    ioregState
	totalMem uint64
}

// New returns the collector for this platform.
func New() *Collector {
	mem, _ := unix.SysctlUint64("hw.memsize")
	return &Collector{totalMem: mem}
}

// Collect takes one sample. It never fails: what could not be read is
// described in Reading.Notes.
func (c *Collector) Collect() Reading {
	ctx, cancel := context.WithTimeout(context.Background(), ioregTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-r", "-w", "0", "-c", "IOAccelerator", "-l").Output()
	if err != nil {
		return Reading{Notes: []string{"ioreg failed: " + err.Error()}}
	}
	return c.state.reading(string(out), time.Now(), c.totalMem)
}
