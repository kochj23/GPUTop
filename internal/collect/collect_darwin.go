package collect

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	ioregTimeout = 5 * time.Second
	psTimeout    = 5 * time.Second

	// powermetrics measures over its own window, so it runs in the
	// background and Collect uses the latest value it produced.
	powermetricsWindowMS = "1000"
	powermetricsTimeout  = 10 * time.Second
	powermetricsPause    = time.Second
	powermetricsBackoff  = 15 * time.Second
	powerMaxAge          = 15 * time.Second
)

// Collector samples the GPUs of this machine. Rates are measured against the
// previous Collect call, so call it once to prime before trusting the output.
type Collector struct {
	state      ioregState
	totalMem   uint64
	privileged bool
	power      powerPoller
}

// New returns the collector for this platform.
func New() *Collector {
	mem, _ := unix.SysctlUint64("hw.memsize")
	c := &Collector{totalMem: mem, privileged: Privileged()}
	if c.privileged {
		go c.power.loop()
	}
	return c
}

// Debug has no raw data to show on this platform.
func (c *Collector) Debug(w io.Writer) {
	fmt.Fprintln(w, "gputop debug dumps DRM fdinfo and is only meaningful on Linux")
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
	x := macExtra{TotalMem: c.totalMem, Privileged: c.privileged, PowerWatts: c.power.latest()}
	// One ps call for every process, not one per process.
	psCtx, psCancel := context.WithTimeout(context.Background(), psTimeout)
	defer psCancel()
	if ps, err := exec.CommandContext(psCtx, "/bin/ps", "-axo", "pid=,user=,command=").Output(); err == nil {
		x.Processes = parsePS(string(ps))
	}
	return c.state.reading(string(out), time.Now(), x)
}

// powerPoller keeps the most recent GPU power figure from powermetrics,
// which only root may run. NOTE: fixture-tested; not yet run on hardware.
type powerPoller struct {
	mu    sync.Mutex
	watts float64
	at    time.Time
}

func (p *powerPoller) loop() {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), powermetricsTimeout)
		out, err := exec.CommandContext(ctx, "/usr/bin/powermetrics",
			"--samplers", "gpu_power", "-n", "1", "-i", powermetricsWindowMS).Output()
		cancel()
		watts, ok := parsePowermetricsGPUPower(string(out))
		if err != nil || !ok {
			time.Sleep(powermetricsBackoff)
			continue
		}
		p.mu.Lock()
		p.watts, p.at = watts, time.Now()
		p.mu.Unlock()
		time.Sleep(powermetricsPause)
	}
}

// latest returns the last reading, or nil if there is none recent enough.
func (p *powerPoller) latest() *float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.at.IsZero() || time.Since(p.at) > powerMaxAge {
		return nil
	}
	return ptr(p.watts)
}
