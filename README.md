# GPUTop

[![CI](https://github.com/kochj23/GPUTop/actions/workflows/ci.yml/badge.svg)](https://github.com/kochj23/GPUTop/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-no%20cgo-00ADD8)
![Platforms](https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20%7C%20Windows-informational)
![License](https://img.shields.io/badge/license-MIT-green)

`gputop` is `top` for GPUs: a terminal display, a one-shot text/JSON snapshot
for scripts, and a small HTTP daemon with a JSON API and Prometheus metrics.
One static Go binary, no cgo, no root.

Written by Jordan Koch.

**See it in action:** [three-minute narrated tour on YouTube](https://youtu.be/lc9gEUPa9Jw) (macOS and Linux, real output). Background: [What is a GPU's load average?](https://nova.digitalnoise.net/tech/2026-12-31-what-is-a-gpu-s-load-average-building-gputop/)

## Why: a GPU load average

Every GPU monitor shows what the GPU is doing *this second*. That is the wrong
number for the questions that matter on a shared or headless machine: *has
this box been busy for the last quarter of an hour, or did I just catch a
spike?* Unix answered that for CPUs decades ago with the load average, and
`uptime` still prints it.

`gputop` keeps the same three exponentially damped averages for GPUs:

```
$ gputop load
gpu load average: 0.42, 0.31, 0.12
```

- A GPU pegged at 100 % has a load of **1.00**. The host figure is the sum
  over GPUs, so two saturated cards read 2.00.
- The numbers are the 1, 5 and 15 minute averages, updated on every sample as
  `load = load*e + u*(1-e)` with `e = exp(-interval/period)`, the kernel's
  formula.
- An average only covers the time something has been sampling. Every output
  carries `window_seconds` so a real 15-minute figure can be told from a
  20-second one, and `gputop serve` exists to keep the history running.

## Install

Requires Go 1.26 or later to build.

```
go install github.com/kochj23/GPUTop/cmd/gputop@latest
```

or from a checkout:

```
make build        # ./gputop for this machine
make test         # go vet + go test
make cross        # dist/gputop-{linux,darwin,windows}-{amd64,arm64}
```

The binary is self-contained: copy it to a server with `scp` and run it.

## Commands

| Command | What it does |
| --- | --- |
| `gputop` | Live display. `q` quit, `p` sort by GPU %, `m` sort by memory. Prints one plain snapshot instead if stdout is not a terminal. |
| `gputop --once` | One plain-text snapshot (two samples one interval apart, so rates exist), then exit. |
| `gputop --json` | The same snapshot as JSON. This is the form to use over ssh. |
| `gputop load [--addr host:port]` | Prints `gpu load average: a, b, c` on stdout. Asks a local `gputop serve` if one answers; otherwise samples for 3 seconds. Where the figures came from, and over what window, goes to stderr. |
| `gputop serve [--addr 127.0.0.1:9400]` | Samples continuously and serves the HTTP API. |
| `gputop version` | Prints the version. |

`--interval` (default `1s`) sets the sampling interval for the live display,
snapshots and `serve`.

```
$ gputop --once
gputop 0.1.0 - example-host - sampling 1s - gpu load average: 0.10, 0.10, 0.10
(averages cover only the 1s sampled so far; 'gputop serve' keeps 1/5/15 min history)

GPU 0  Apple M5 Pro (20-core GPU)  [Apple]  load 0.10, 0.10, 0.10  (util via ioreg)
  util [|||                           ]  10.0%  temp n/a  power n/a
  mem  [                              ]   1.3%  823 MiB / 64.0 GiB

     PID  GPU    GPU%         MEM  NAME
     175    0     8.6         n/a  WindowServer
     489    0     1.3         n/a  Terminal
  (95 idle GPU clients not shown)
```

## HTTP API

`gputop serve` is read-only: every endpoint is `GET`, anything else gets
`405`. It binds to loopback by default.

| Endpoint | Content |
| --- | --- |
| `/api/v1/snapshot` | Everything (schema below). |
| `/api/v1/gpus` | `timestamp` and `gpus`. |
| `/api/v1/processes` | `timestamp`, `partial`, `processes`, `notes`. |
| `/api/v1/load` | `timestamp`, `interval_seconds`, `window_seconds`, host `load`, and per-GPU `index`/`name`/`load`. |
| `/healthz` | `{"status": "ok"}` |
| `/metrics` | Prometheus text format. |

Prometheus metrics, labelled `gpu` (index), `name`, `vendor`:
`gputop_gpu_utilization_ratio`, `gputop_gpu_memory_used_bytes`,
`gputop_gpu_memory_total_bytes`, `gputop_gpu_shared_memory_used_bytes`,
`gputop_gpu_shared_memory_total_bytes`, `gputop_gpu_temperature_celsius`,
`gputop_gpu_power_watts`, `gputop_gpu_load1`, `gputop_gpu_load5`,
`gputop_gpu_load15`; and unlabelled `gputop_load1`, `gputop_load5`,
`gputop_load15` (host total) and `gputop_window_seconds`. A metric whose value
is unknown for a GPU is absent for that GPU, never zero.

### Snapshot schema

Field names are snake_case and stable. A value the platform cannot supply is
`null`; it is never omitted and never faked as zero.

| Field | Type | Meaning |
| --- | --- | --- |
| `host` | string | Hostname. |
| `platform` | string | `GOOS/GOARCH` of the binary. |
| `version` | string | gputop version. |
| `timestamp` | string | RFC 3339, UTC. |
| `interval_seconds` | number | Configured sampling interval. |
| `window_seconds` | number | How long this process has been sampling. The load averages cover at most this long. |
| `load` | object | Host total: `load1`, `load5`, `load15` (sum over GPUs). |
| `gpus[].index` | integer | Position in this list; `processes[].gpu_index` refers to it. |
| `gpus[].name`, `vendor` | string | See "How the numbers are obtained". |
| `gpus[].utilization_percent` | number | 0..100. |
| `gpus[].utilization_source` | string | `ioreg`, `nvidia-smi`, `gpu_busy_percent`, `fdinfo`, `rc6`, `pdh` or `none`. |
| `gpus[].memory_used_bytes`, `memory_total_bytes` | integer or null | Dedicated memory (VRAM; unified memory on Apple silicon). |
| `gpus[].shared_memory_used_bytes`, `shared_memory_total_bytes` | integer or null | System memory used by the GPU (amdgpu GTT, Windows shared usage). On an integrated GPU this is where the real usage is. |
| `gpus[].temperature_celsius`, `power_watts` | number or null | |
| `gpus[].load` | object | This GPU's `load1`, `load5`, `load15`. |
| `processes[].pid`, `name`, `gpu_index` | | One entry per process per GPU. |
| `processes[].gpu_percent` | number or null | Share of the GPU over the last interval. |
| `processes[].memory_bytes` | integer or null | |
| `partial` | boolean | `true` when some processes could not be inspected (normally: other users' processes, not running as root). |
| `notes` | string[] | Plain statements of what is estimated or unavailable on this machine. |

A real snapshot from an Apple M5 Pro (hostname replaced; the process list,
97 entries on that machine, cut to three):

```json
{
  "host": "example-host",
  "platform": "darwin/arm64",
  "version": "0.1.0",
  "timestamp": "2026-12-31T20:49:16.432872Z",
  "interval_seconds": 1,
  "window_seconds": 1.029591417,
  "load": {
    "load1": 0.13,
    "load5": 0.13,
    "load15": 0.13
  },
  "gpus": [
    {
      "index": 0,
      "name": "Apple M5 Pro (20-core GPU)",
      "vendor": "Apple",
      "utilization_percent": 13,
      "utilization_source": "ioreg",
      "memory_used_bytes": 1490157568,
      "memory_total_bytes": 68719476736,
      "shared_memory_used_bytes": null,
      "shared_memory_total_bytes": null,
      "temperature_celsius": null,
      "power_watts": null,
      "load": {
        "load1": 0.13,
        "load5": 0.13,
        "load15": 0.13
      }
    }
  ],
  "processes": [
    {
      "pid": 175,
      "name": "WindowServer",
      "gpu_index": 0,
      "gpu_percent": 8.03,
      "memory_bytes": null
    },
    {
      "pid": 489,
      "name": "Terminal",
      "gpu_index": 0,
      "gpu_percent": 0.95,
      "memory_bytes": null
    },
    {
      "pid": 529,
      "name": "Finder",
      "gpu_index": 0,
      "gpu_percent": 0,
      "memory_bytes": null
    }
  ],
  "partial": false,
  "notes": [
    "per-process GPU % is an estimate from accumulated GPU time in the I/O registry; per-process GPU memory is not available on macOS",
    "temperature and power need root (powermetrics) on macOS and are not reported",
    "memory total is system RAM: Apple silicon GPUs share unified memory"
  ]
}
```

## Platform support

| Platform | GPU utilisation | Memory | Temp / power | Per-process | Status |
| --- | --- | --- | --- | --- | --- |
| macOS, Apple silicon | yes | used; total is system RAM | no (needs root) | GPU % (estimate); no memory | Run on real hardware (M5 Pro) |
| Linux, AMD (amdgpu) | yes | VRAM and GTT | yes (hwmon) | GPU % and memory, own processes only without root | Run on real hardware (Radeon 860M): utilisation, memory, temperature and power agree with sysfs. Per-process path fixture-tested only (no readable GPU client on the test machine) |
| Linux, Intel (i915) | yes, see limits below | no | no | GPU % and memory, own processes only without root | Run on real hardware (Core Ultra, Arc graphics): the RC6 figure agrees with the raw sysfs counters. The fdinfo path (utilisation and per-process) is fixture-tested only, for the same reason |
| Linux, Intel (xe) | from fdinfo, own processes only without root | no | no | as i915 | Fixture-tested only |
| Linux, NVIDIA | yes (`nvidia-smi`) | yes | yes | memory of compute apps; no GPU % | Fixture-tested only: no NVIDIA hardware was available |
| Windows (AMD, Intel, NVIDIA) | yes | dedicated and shared | no (NVIDIA: via `nvidia-smi`) | GPU % and dedicated memory | **Builds and is fixture-tested; not yet run on real hardware** |

Honest limitations:

- **No root, ever.** Everything here works as an ordinary user, and the price
  is stated in the output rather than hidden: `partial` and `notes`.
- **Linux per-process data covers only processes you may read.** DRM fdinfo
  lives in `/proc/<pid>/fdinfo`, which is readable by the process owner and
  root. On both Linux test machines the GPU work belonged to other users, so
  the process table was empty and `partial` was `true`. Run as the user that
  owns the workload (or as root) to see it.
- **Intel utilisation has two sources and neither is exact.** When every
  process is readable, utilisation is summed from fdinfo engine time
  (`"utilization_source": "fdinfo"`). Otherwise on i915 it is the fraction of
  time the GPU was *not* in the RC6 idle state (`"rc6"`), which covers all
  users but is an upper bound on busy time: a GPU that is awake is not
  necessarily working. On xe, or where RC6 residency is unreadable, it is the
  fdinfo sum of visible processes, a lower bound. `notes` says which applied.
- **Integrated AMD GPUs** report a small `memory_total_bytes` (the VRAM
  carve-out); what applications actually use shows up as shared memory.
- **macOS process names** come from the I/O registry and are cut at 16
  characters. Intel Macs are untested.
- **GPU names on Linux** are vendor, driver and PCI ids
  (`AMD amdgpu [1002:1114]`): no PCI database is shipped.
- **Windows** code compiles, is vetted and its counter parsing is tested
  against a hand-written fixture, but it has never executed on a Windows
  machine. CI on `windows-latest` is its first real run. Treat it as untested
  until someone reports otherwise.

## How the numbers are obtained

**macOS.** One call per sample to
`ioreg -r -w 0 -c IOAccelerator -l`. The accelerator's
`PerformanceStatistics` dictionary gives `Device Utilization %` and
`In use system memory`; `model` and `gpu-core-count` give the name. Each child
user client carries `IOUserClientCreator` ("pid N, name") and an `AppUsage`
array with `accumulatedGPUTime` in nanoseconds; the growth of that counter
between two samples, divided by wall-clock time, is the per-process GPU %. On
the test machine the per-process figures summed to within about one point of
the device utilisation, but Apple does not document these keys, so the figure
is labelled an estimate. `powermetrics` is not used because it needs root.

**Linux, amdgpu.** sysfs under `/sys/class/drm/cardN/device`:
`gpu_busy_percent`, `mem_info_vram_{used,total}`,
`mem_info_gtt_{used,total}`, and `hwmon*/temp1_input`,
`hwmon*/power1_average` (or `power1_input`).

**Linux, per-process and Intel.** The DRM fdinfo interface: for every fd of
every readable process, `/proc/<pid>/fdinfo/<fd>` lines `drm-driver`,
`drm-pdev`, `drm-client-id`, `drm-engine-<name>: <ns> ns` (i915, amdgpu),
`drm-cycles-<name>` / `drm-total-cycles-<name>` (xe) and `drm-total-*` /
`drm-memory-*`. Clients are deduplicated by device and `drm-client-id`. A
process's GPU % is the sum of its engine-time deltas over the interval,
capped at 100. Whole-GPU utilisation from fdinfo is, per engine, the sum over
clients capped at 100 %, then the busiest engine: engines run in parallel, so
adding render to video would overstate a GPU that is half idle. The i915
RC6 figure is `1 - delta(rc6_residency_ms) / interval` from
`/sys/class/drm/cardN/gt/gt*/`, taking the busier GT.

**NVIDIA (Linux and Windows).** When `nvidia-smi` is on `PATH`:
`--query-gpu=index,uuid,name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw`
and `--query-compute-apps=gpu_uuid,pid,process_name,used_memory`, both with
`--format=csv,noheader,nounits`. `[N/A]` fields become `null`.

**Windows.** The built-in performance counters, read through the PDH API
(`PdhAddEnglishCounterW`, so localised systems work):
`\GPU Engine(*)\Utilization Percentage`,
`\GPU Adapter Memory(*)\Dedicated Usage` and `Shared Usage`, and
`\GPU Process Memory(*)\Dedicated Usage`. Instance names embed `pid_<N>`,
`luid_<high>_<low>` and `engtype_<3D|VideoDecode|...>`; utilisation is summed
per engine type and the busiest type is reported, capped at 100, for the
adapter and for each process. Adapter names, vendors and memory sizes come
from `HKLM\SOFTWARE\Microsoft\DirectX\*` (`AdapterLuid`, `Description`,
`VendorId`, `DedicatedVideoMemory`, `SharedSystemMemory`): unlike
`Win32_VideoController.AdapterRAM`, which is 32-bit and wrong above 4 GB,
those sizes are 64-bit and the LUID matches the counters. An adapter missing
from the registry is still reported, as `GPU luid 0x...` with unknown total
memory.

**Load average.** For each GPU and each period, gputop runs the kernel
recurrence above on the utilisation fraction. The kernel starts its average at
zero at boot; a tool that may have been running for three seconds cannot, or a
pegged GPU would read 0.05. So the same recurrence is also run on a constant
1, and the reported load is the ratio of the two: the damped average over the
time actually observed. After a few periods the divisor is 1 and the result
is exactly the kernel formula.

## Security

`gputop serve` has no authentication and its process list reveals what is
running. It listens on loopback unless told otherwise, rejects non-`GET`
requests, sends no CORS headers, and, while bound to loopback, refuses
requests whose `Host` header is not a loopback name (DNS rebinding). If you
bind it to a routable address, put it behind a firewall or an authenticating
reverse proxy. See [SECURITY.md](SECURITY.md).

## License

MIT. Copyright (c) 2026 Jordan Koch. See [LICENSE](LICENSE).
