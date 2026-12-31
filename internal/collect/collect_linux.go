package collect

import "time"

// Collector samples the GPUs of this machine. Rates are measured against the
// previous Collect call, so call it once to prime before trusting the output.
type Collector struct {
	drm DRM
}

// New returns the collector for this platform.
func New() *Collector {
	return &Collector{drm: DRM{SysRoot: "/sys", ProcRoot: "/proc"}}
}

// Collect takes one sample. It never fails: what could not be read is
// described in Reading.Notes. NVIDIA cards come from nvidia-smi when it is
// installed; everything else from sysfs and DRM fdinfo.
func (c *Collector) Collect() Reading {
	r, ok := nvidiaReading()
	c.drm.SkipVendor = 0
	if ok {
		c.drm.SkipVendor = vendorNVIDIA
	}
	r.merge(c.drm.Collect(time.Now()))
	if len(r.GPUs) == 0 {
		r.Notes = append(r.Notes, "no GPU found under /sys/class/drm and nvidia-smi is not on PATH")
	}
	return r
}
