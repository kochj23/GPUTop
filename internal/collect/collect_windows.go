package collect

import (
	"fmt"
	"io"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// NOTE: this file compiles and is vetted for GOOS=windows, and the counter
// parsing it feeds (wincounters.go) is fixture-tested, but it has not yet
// been run on real Windows hardware.

const (
	pdhFmtDouble        = 0x00000200
	pdhMoreData         = 0x800007D2
	pdhCStatusValidData = 0
	pdhCStatusNewData   = 1
	pdhArrayRetries     = 3

	// The DirectX registry key lists adapters with 64-bit memory sizes and
	// their LUIDs. (Win32_VideoController.AdapterRAM is 32-bit and wrong
	// above 4 GB, and carries no LUID to match against the counters.)
	directXKey = `SOFTWARE\Microsoft\DirectX`
)

var (
	pdh                   = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQuery      = pdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglish     = pdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollect        = pdh.NewProc("PdhCollectQueryData")
	procPdhGetFormatArray = pdh.NewProc("PdhGetFormattedCounterArrayW")
)

// pdhItem mirrors PDH_FMT_COUNTERVALUE_ITEM_W with a double value on 64-bit
// Windows: a name pointer, then {DWORD status; (padding); double value}.
type pdhItem struct {
	name   *uint16
	status uint32
	_      uint32
	value  float64
}

// Collector samples the GPUs of this machine. Rates are measured against the
// previous Collect call, so call it once to prime before trusting the output.
type Collector struct {
	query    uintptr
	counters [4]uintptr // engine, adapter memory, shared memory, process memory
	err      string
}

// New returns the collector for this platform.
func New() *Collector {
	c := &Collector{}
	if err := pdh.Load(); err != nil {
		c.err = "pdh.dll is not available: " + err.Error()
		return c
	}
	if r, _, _ := procPdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&c.query))); r != 0 {
		c.err = "PdhOpenQuery failed"
		return c
	}
	for i, path := range []string{winCounterEngine, winCounterAdapterMem, winCounterSharedMem, winCounterProcessMem} {
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			continue
		}
		// A counter that cannot be added (old Windows, no WDDM 2 driver)
		// leaves its handle zero and is skipped when reading.
		procPdhAddEnglish.Call(c.query, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&c.counters[i])))
	}
	return c
}

// counterValues reads every instance of a wildcard counter.
func counterValues(counter uintptr) []CounterValue {
	if counter == 0 {
		return nil
	}
	itemSize := uint32(unsafe.Sizeof(pdhItem{}))
	// The instance set can change between the sizing call and the read, so
	// retry a few times on PDH_MORE_DATA.
	for range pdhArrayRetries {
		var size, count uint32
		r, _, _ := procPdhGetFormatArray.Call(counter, pdhFmtDouble,
			uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
		if uint32(r) != pdhMoreData || size == 0 {
			return nil
		}
		// PDH writes the items followed by the name strings they point to.
		buf := make([]pdhItem, size/itemSize+1)
		size = uint32(len(buf)) * itemSize
		r, _, _ = procPdhGetFormatArray.Call(counter, pdhFmtDouble,
			uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buf[0])))
		if uint32(r) == pdhMoreData {
			continue
		}
		if r != 0 || int(count) > len(buf) {
			return nil
		}
		values := make([]CounterValue, 0, count)
		for _, it := range buf[:count] {
			if it.name == nil || (it.status != pdhCStatusValidData && it.status != pdhCStatusNewData) {
				continue
			}
			values = append(values, CounterValue{Instance: windows.UTF16PtrToString(it.name), Value: it.value})
		}
		return values
	}
	return nil
}

// registryAdapters reads adapter names, vendors, LUIDs and memory sizes.
func registryAdapters() []winAdapter {
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, directXKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer root.Close()
	names, _ := root.ReadSubKeyNames(-1)
	var adapters []winAdapter
	for _, name := range names {
		k, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		luid, _, err := k.GetIntegerValue("AdapterLuid")
		if err == nil {
			a := winAdapter{LUID: luid}
			a.Name, _, _ = k.GetStringValue("Description")
			vendor, _, _ := k.GetIntegerValue("VendorId")
			a.VendorID = uint32(vendor)
			a.DedicatedBytes, _, _ = k.GetIntegerValue("DedicatedVideoMemory")
			a.SharedBytes, _, _ = k.GetIntegerValue("SharedSystemMemory")
			adapters = append(adapters, a)
		}
		k.Close()
	}
	return adapters
}

// Privileged reports whether the process token is elevated.
func Privileged() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// processNames maps pid to executable name; no admin rights needed.
func processNames() map[int]string {
	names := map[int]string{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return names
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		names[int(e.ProcessID)] = windows.UTF16ToString(e.ExeFile[:])
	}
	return names
}

// Debug has no raw data to show on this platform.
func (c *Collector) Debug(w io.Writer) {
	fmt.Fprintln(w, "gputop debug dumps DRM fdinfo and is only meaningful on Linux")
}

// Collect takes one sample. It never fails: what could not be read is
// described in Reading.Notes. NVIDIA cards come from nvidia-smi when it is
// installed; everything else from the GPU performance counters.
func (c *Collector) Collect() Reading {
	r := c.collect()
	// Owner and command line of other users' processes need elevation on
	// Windows; the executable name stands in for the command.
	describe(r.Processes, func(int) (procInfo, bool) { return procInfo{}, false })
	return r
}

func (c *Collector) collect() Reading {
	r, ok := nvidiaReading()
	if c.err != "" {
		r.Notes = append(r.Notes, c.err)
		return r
	}
	var skip uint32
	if ok {
		skip = vendorNVIDIA
	}
	if status, _, _ := procPdhCollect.Call(c.query); status != 0 {
		r.Notes = append(r.Notes, "GPU performance counters could not be collected")
		return r
	}
	counters := winCounters{
		Engine:     counterValues(c.counters[0]),
		AdapterMem: counterValues(c.counters[1]),
		SharedMem:  counterValues(c.counters[2]),
		ProcessMem: counterValues(c.counters[3]),
	}
	names := processNames()
	r.merge(winReading(counters, registryAdapters(), func(pid int) string { return names[pid] }, skip))
	return r
}
