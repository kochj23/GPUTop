# GPUTop

[![CI](https://github.com/kochj23/GPUTop/actions/workflows/ci.yml/badge.svg)](https://github.com/kochj23/GPUTop/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-no%20cgo-00ADD8)
![Platforms](https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20%7C%20Windows-informational)
![License](https://img.shields.io/badge/license-MIT-green)

`gputop` is `top` for GPUs: an htop-style terminal display, a one-shot
text/JSON snapshot for scripts, and a small HTTP daemon with a JSON API and
Prometheus metrics. One static Go binary, no cgo. It needs no root, and says
what it could not see without it; `--sudo` fills the gaps when you want them
filled.

Written by Jordan Koch.

**See it in action:** [three-minute narrated tour of 0.2 on YouTube](https://youtu.be/pzy9fQUkjJU) (macOS and Linux, with and without root, real output). Background: [What is a GPU's load average?](https://nova.digitalnoise.net/tech/2026-12-31-what-is-a-gpu-s-load-average-building-gputop/)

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

### What the number is not

**It is smoothed utilisation, not queued demand.** The Unix CPU load average
counts tasks that are running *or waiting*, so it can read 40 on a 32-core
machine and tell you work is queuing. A GPU exposes no run queue, so this
figure is an average of "how busy was the card", capped at 1.00 per GPU. The
time constants match `uptime`; the meaning does not. A load of 1.00 says the
GPU was saturated. It cannot tell one job that fills the card from five jobs
waiting behind each other. Use it to answer "is this GPU free?", not "how
much more work is waiting for it?".

**A gap is not idle time.** Three rules keep a missing observation from
looking like spare capacity:

- A sample vouches for at most three sampling intervals. If gputop was not
  looking for longer (the machine slept, a driver call hung), the rest of the
  gap is unobserved and is left out of the average rather than filled with
  the next reading.
- A reading with no utilisation figure (`"utilization_source": "none"`, or a
  GPU missing from the sample) is unobserved, not zero.
- Averages from different utilisation sources are never mixed. If the source
  changes, for example from the RC6 upper bound to measured engine time, the
  average for that GPU restarts instead of showing a workload that seems to
  vanish.

Every GPU therefore carries two more fields next to its load:
`load_coverage` (per period, the fraction of the window backed by real
samples from the current source, 0..1) and `utilization_age_seconds` (how
long since that GPU last gave a reading). A load of 0.10 with a coverage of
0.05 is a guess; with a coverage of 1.00 it is a measurement. When less than
90 % of the last minute is covered on a long-running sampler, a note says so.
Check both before using the load for placement or alerting.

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
| `gputop` | Live htop-style display (see below). `q` quit, `p` sort by GPU %, `m` sort by memory, `h` for every key. Prints one plain snapshot instead if stdout is not a terminal. |
| `gputop --once` | One plain-text snapshot (two samples one interval apart, so rates exist), then exit. |
| `gputop --json` | The same snapshot as JSON. This is the form to use over ssh. |
| `gputop load [--addr host:port]` | Prints `gpu load average: a, b, c` on stdout. Asks a local `gputop serve` if one answers; otherwise samples for 3 seconds. Where the figures came from, and over what window, goes to stderr. |
| `gputop serve [--addr 127.0.0.1:9400]` | Samples continuously and serves the HTTP API. |
| `gputop version` | Prints the version. |
| `gputop debug` | Linux: prints the raw `drm-*` fdinfo lines of every visible GPU client. Attach it to bug reports. |

`--sudo` works with every command: it re-runs gputop through `sudo` for
complete data. See [Running as root](#running-as-root).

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

## The live display

`gputop` on a terminal draws a full-screen display modelled on htop. This is
a real frame from an Apple M5 Pro in a 100x16 terminal (hostname and user
replaced, one third-party application row removed):

```
  0[|||||||                                                                                    7.0%]
Mem[|||||||||||||||||||||||||||                                                           18.4G/64G]
    Apple M5 Pro (20-core GPU)  via ioreg  ▁▁▁
  GPU load average: 0.08 0.08 0.08  window 3s  user  example-host  gputop 0.2.0
    PID USER      GPU  GPU%     MEM      TIME COMMAND
    175 _windows…   0   2.0     n/a   7:40:14 /System/Library/PrivateFrameworks/SkyLight.framework/R
    489 alice       0   1.3     n/a  14:13.60 /System/Applications/Utilities/Terminal.app/Contents/M






99 idle clients hidden (t shows them) | per-process GPU % is an estimate from accumulated GPU time …
F1Help  F3SearchF4FilterF5Idle  F6SortByF10Quit
```

From top to bottom:

- **Meters**, one block per GPU: utilisation (`0[||||   7.0%]`, labelled with
  the GPU index), `Mem[...]` for dedicated memory and `Shr[...]` for shared
  memory when the platform reports it. Bars are green below 60 %, yellow from
  60 % and red from 85 %. Under them: the GPU's name, temperature and power
  when known, where the utilisation figure comes from, and a sparkline of
  recent utilisation. With two or more GPUs and at least 100 columns the
  blocks sit side by side in two columns, as htop does with CPUs.
- **Status line**: `GPU load average: 1m 5m 15m`, the sampling window the
  averages cover, `root` or `user`, the host, and any active filter, user
  filter or `PAUSED`.
- **Process table** with a highlighted header (the sort column stands out)
  and a selection bar: `PID`, `USER`, `GPU` (index), `GPU%`, `MEM`, `TIME`,
  `COMMAND`. `TIME` is GPU time, not CPU time: what the process's open GPU
  clients have accumulated. Narrow terminals drop `TIME` (below 72 columns)
  and then `USER` (below 60); columns with no data on a platform are left
  out. Clients that are idle and hold no memory are hidden until you press
  `t`.
- **Notes line**: what is partial or estimated on this machine, on one line,
  cut with an ellipsis.
- **Key bar**: `F1Help F3Search F4Filter F5Idle F6SortBy F10Quit`; it becomes
  the prompt while you type a search or filter.

Nothing is ever drawn outside the terminal; the size is re-read every frame,
so resizing just works. There is no mouse support.

| Key | Action |
| --- | --- |
| `Up` `Down` `PgUp` `PgDn` `Home` `End` | Move the selection; the table scrolls with it |
| `P` `M` `N` (or `p` `m` `n`) | Sort by GPU %, memory, PID |
| `<` `>` or `F6` | Previous / next sort column (GPU %, MEM, PID, USER, TIME, COMMAND) |
| `I` | Invert the sort order |
| `/` or `F3` | Incremental search by command. `F3` again: next match. `Enter` keeps the selection, `Esc` returns to where you were |
| `\` or `F4` | Filter by command as you type. `Enter` keeps the filter, `Esc` clears it |
| `u` | Show only one user's processes; each press moves to the next user, then back to everyone |
| `t` or `F5` | Show or hide idle GPU clients |
| `Space` | Pause / resume the display. Sampling continues, so the load averages stay true |
| `h` `?` or `F1` | Help overlay; any key closes it |
| `q` `F10` or `Ctrl-C` | Quit |

Searching and filtering match the command line case-insensitively. Arrow and
function keys are decoded from both the CSI and SS3 escape forms, so they work
whether or not the terminal is in application-cursor mode.

## Running as root

gputop never needs root. Without it, some things are invisible, and the
output says so (`"partial": true`, `"privileged": false`, and a note). With
it, they are filled in:

| Platform | What root adds | Verified |
| --- | --- | --- |
| Linux, Intel (i915) | Every user's GPU clients: per-process GPU %, memory, GPU time. Utilisation is measured from fdinfo engine time (`"utilization_source": "fdinfo"`) instead of the RC6 upper bound. `partial` becomes `false`. | Yes, on hardware: see below |
| Linux, AMD (amdgpu) | Every user's GPU clients and their memory. `partial` becomes `false`. Per-process GPU % only if the driver exposes engine time for the workload. | Yes, on hardware: see below |
| Linux, NVIDIA | Nothing: `nvidia-smi` already sees all processes. | Unprivileged run reported by an outside tester on a DGX Spark (GB10, Linux arm64, 0.2.0): snapshot, JSON, `load`, `serve` and `/metrics` worked, and the load average tracked a 95-second CUDA load and its decay. Root not tried; discrete NVIDIA cards not yet reported |
| macOS | GPU power, from `powermetrics --samplers gpu_power`. No temperature: on Apple silicon `powermetrics` has no `smc` sampler. Everything else is already complete without root. | **Fixture-tested only; not run on hardware** (no root was available on the test Mac) |
| Windows | Nothing yet. `privileged` reports whether the token is elevated. | Elevated runs not reported |

What the two Linux test machines showed, same binary, seconds apart:

| | unprivileged | `sudo` |
| --- | --- | --- |
| Intel Core Ultra (i915): `partial` | `true` (657 of 765 processes unreadable) | `false` |
| processes listed | 1 (the only one owned by the invoking user) | 27, owned by two users, each with GPU %, memory and GPU time |
| utilisation | 53.6 % from `rc6` (upper bound) | 13.5 % from `fdinfo`; the per-process figures summed to 13.5 % |
| AMD Radeon 860M (amdgpu): `partial` | `true` (395 of 433 unreadable) | `false` |
| processes listed | 0 | 2, holding 5.1 GiB and 613 MiB (sysfs: 5.7 GiB of GTT and VRAM in use) |
| per-process GPU % | - | `null`: on that machine (kernel 7.0) amdgpu's fdinfo had no `drm-engine-*` lines for those clients although `gpu_busy_percent` read 100. gputop reports "unknown" and says so in a note rather than printing 0 |

### `--sudo`

```
gputop --sudo                # the live display, as root
gputop --sudo --json         # a complete snapshot
gputop serve --sudo          # the daemon, as root, loopback only
```

`--sudo` replaces the process with `sudo -- /absolute/path/to/gputop <the
same arguments without --sudo>`. sudo inherits the terminal and does its own
prompting; gputop never reads, stores or passes on a password. The path is
the running binary's own (`os.Executable`, symlinks resolved), there is no
shell involved, and the environment is handed to sudo untouched for its
policy to filter. If gputop is already root, `--sudo` does nothing. On
Windows it prints how to open an elevated terminal instead.

`gputop serve --sudo` is refused unless `--addr` is a loopback address: an
unauthenticated HTTP daemon running as root should not be on the network.
If you do want a root daemon on another address, that is your decision to
make as the operator: start it as root yourself (`sudo gputop serve --addr
...`, a systemd unit, ...), and read [SECURITY.md](SECURITY.md) first.
Whenever gputop runs as root, everything it serves (process names, command
lines, owners) covers every user on the machine.

## HTTP API

`gputop serve` is read-only: every endpoint is `GET`, anything else gets
`405`. It binds to loopback by default.

| Endpoint | Content |
| --- | --- |
| `/api/v1/snapshot` | Everything (schema below). |
| `/api/v1/gpus` | `timestamp` and `gpus`. |
| `/api/v1/processes` | `timestamp`, `partial`, `processes`, `notes`. |
| `/api/v1/load` | `timestamp`, `interval_seconds`, `window_seconds`, host `load`, and per-GPU `index`/`name`/`load`/`load_coverage`/`utilization_age_seconds`. |
| `/healthz` | `{"status": "ok"}` |
| `/metrics` | Prometheus text format. |

Prometheus metrics, labelled `gpu` (index), `name`, `vendor`:
`gputop_gpu_utilization_ratio`, `gputop_gpu_memory_used_bytes`,
`gputop_gpu_memory_total_bytes`, `gputop_gpu_shared_memory_used_bytes`,
`gputop_gpu_shared_memory_total_bytes`, `gputop_gpu_temperature_celsius`,
`gputop_gpu_power_watts`, `gputop_gpu_load1`, `gputop_gpu_load5`,
`gputop_gpu_load15`, `gputop_gpu_load1_coverage`, `gputop_gpu_load5_coverage`,
`gputop_gpu_load15_coverage`, `gputop_gpu_utilization_age_seconds`; and unlabelled `gputop_load1`, `gputop_load5`,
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
| `gpus[].load` | object | This GPU's `load1`, `load5`, `load15`. Smoothed utilisation, not queue length. |
| `gpus[].load_coverage` | object | `load1`, `load5`, `load15`: the fraction (0..1) of each averaging window backed by real samples from the current utilisation source. Low after start, after a gap, or after the source changed. |
| `gpus[].utilization_age_seconds` | number or null | Seconds since this GPU last gave a utilisation reading; `null` if it never has. |
| `processes[].pid`, `name`, `gpu_index` | | One entry per process per GPU. |
| `processes[].gpu_percent` | number or null | Share of the GPU over the last interval. `null` means unknown, which is not the same as 0. |
| `processes[].memory_bytes` | integer or null | |
| `processes[].user` | string or null | Owner (name, or numeric id if it has no name). |
| `processes[].command` | string | Full command line where the platform gives it (Linux, macOS), otherwise the same as `name`. Control characters are replaced by spaces. |
| `processes[].gpu_time_seconds` | number or null | GPU time accumulated by the process's currently open GPU clients. |
| `partial` | boolean | `true` when some processes could not be inspected (normally: other users' processes, not running as root). |
| `privileged` | boolean | `true` when gputop runs as root (Linux, macOS) or with an elevated token (Windows). |
| `notes` | string[] | Plain statements of what is estimated or unavailable on this machine. |

A real snapshot from an Apple M5 Pro (hostname and user replaced; the process
list, 102 entries on that machine, cut to three):

```json
{
  "host": "example-host",
  "platform": "darwin/arm64",
  "version": "0.2.0",
  "timestamp": "2027-01-01T00:41:28.644132Z",
  "interval_seconds": 1,
  "window_seconds": 1.083024875,
  "load": {
    "load1": 0.09,
    "load5": 0.09,
    "load15": 0.09
  },
  "gpus": [
    {
      "index": 0,
      "name": "Apple M5 Pro (20-core GPU)",
      "vendor": "Apple",
      "utilization_percent": 9,
      "utilization_source": "ioreg",
      "memory_used_bytes": 943063040,
      "memory_total_bytes": 68719476736,
      "shared_memory_used_bytes": null,
      "shared_memory_total_bytes": null,
      "temperature_celsius": null,
      "power_watts": null,
      "load": {
        "load1": 0.09,
        "load5": 0.09,
        "load15": 0.09
      }
    }
  ],
  "processes": [
    {
      "pid": 175,
      "name": "WindowServer",
      "gpu_index": 0,
      "gpu_percent": 3.23,
      "memory_bytes": null,
      "user": "_windowserver",
      "command": "/System/Library/PrivateFrameworks/SkyLight.framework/Resources/WindowServer -daemon",
      "gpu_time_seconds": 27614.49
    },
    {
      "pid": 489,
      "name": "Terminal",
      "gpu_index": 0,
      "gpu_percent": 1.57,
      "memory_bytes": null,
      "user": "alice",
      "command": "/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal",
      "gpu_time_seconds": 853.55
    },
    {
      "pid": 529,
      "name": "Finder",
      "gpu_index": 0,
      "gpu_percent": 0,
      "memory_bytes": null,
      "user": "alice",
      "command": "/System/Library/CoreServices/Finder.app/Contents/MacOS/Finder",
      "gpu_time_seconds": 0.16
    }
  ],
  "partial": false,
  "privileged": false,
  "notes": [
    "per-process GPU % is an estimate from accumulated GPU time in the I/O registry; per-process GPU memory is not available on macOS",
    "GPU power needs root on macOS (run `gputop --sudo`); GPU temperature is not available",
    "memory total is system RAM: Apple silicon GPUs share unified memory"
  ]
}
```

New fields are only ever added; existing ones keep their names and meaning.
`privileged`, `user`, `command` and `gpu_time_seconds` arrived in 0.2.0.

## Platform support

| Platform | GPU utilisation | Memory | Temp / power | Per-process | Status |
| --- | --- | --- | --- | --- | --- |
| macOS, Apple silicon | yes | used; total is system RAM | power as root only; no temperature | GPU % (estimate), GPU time, user, command; no memory | Run on real hardware (M5 Pro) unprivileged. The root-only power reading is fixture-tested only |
| Linux, AMD (amdgpu) | yes | VRAM and GTT | yes (hwmon) | memory, user, command; GPU % when the driver exposes engine time. Own processes only without root | Run on real hardware (Radeon 860M), unprivileged and as root. Utilisation, memory, temperature and power agree with sysfs. Per-process GPU % is fixture-tested only: the driver exposed no engine time there |
| Linux, Intel (i915) | yes, see limits below | no | no | GPU %, memory, GPU time, user, command. Own processes only without root | Run on real hardware (Core Ultra, Arc graphics), unprivileged and as root: both the RC6 and the fdinfo paths |
| Linux, Intel (xe) | from fdinfo, own processes only without root | no | no | as i915, without GPU time | Fixture-tested only |
| Linux, NVIDIA | yes (`nvidia-smi`) | yes | yes | memory of compute apps, user, command; no GPU % | Run on real hardware by an outside tester (DGX Spark, GB10, Linux arm64, unified memory) with 0.2.0 and 0.3.0; the parser tests now use that machine's real `nvidia-smi` output. The driver reports no GPU memory there, and a note says so. Discrete cards on Linux: fixture-tested only |
| Windows (AMD, Intel, NVIDIA) | yes | dedicated and shared | no (NVIDIA: via `nvidia-smi`) | GPU % and dedicated memory; no user or command line | One outside user reports it working on Windows with an NVIDIA RTX 5090. That is a second-hand "it works": which commands were run and whether the numbers were checked against another tool was not recorded. AMD and Intel on Windows: fixture-tested only (CI on `windows-latest` runs `gputop --json` as a smoke test, on a runner that may have no GPU) |

Honest limitations:

- **Root is optional, and its absence is reported, not hidden**: `partial`,
  `privileged` and `notes`. See [Running as root](#running-as-root).
- **Linux per-process data covers only processes you may read.** DRM fdinfo
  lives in `/proc/<pid>/fdinfo`, which is readable by the process owner and
  root. Run as the user that owns the workload, or use `--sudo`.
- **Intel utilisation has two sources.** When every process is readable (as
  root), utilisation is summed from fdinfo engine time
  (`"utilization_source": "fdinfo"`). Otherwise on i915 it is the fraction of
  time the GPU was *not* in the RC6 idle state (`"rc6"`), which covers all
  users but is an upper bound on busy time: a GPU that is awake is not
  necessarily working. On the test machine, in runs seconds apart, RC6 gave
  53.6 % where fdinfo as root gave 13.5 %. On xe, or where RC6 residency is unreadable,
  it is the fdinfo sum of visible processes, a lower bound. `notes` says
  which applied.
- **amdgpu may not expose per-process engine time.** Where it does not,
  `gpu_percent` is `null` and the live display shows `n/a`.
- **Integrated AMD GPUs** report a small `memory_total_bytes` (the VRAM
  carve-out); what applications actually use shows up as shared memory.
- **macOS process names** (`name`) come from the I/O registry and are cut at
  16 characters; `command` has the full command line. Intel Macs are
  untested.
- **GPU names on Linux** are vendor, driver and PCI ids
  (`AMD amdgpu [1002:1114]`): no PCI database is shipped.
- **Windows** code compiles, is vetted and its counter parsing is tested
  against a hand-written fixture. One outside user has reported it working
  on Windows with an NVIDIA RTX 5090; nothing more detailed than that is
  recorded, so the console handling of the live display (virtual terminal
  input and output modes) and the accuracy of the counters are still
  unconfirmed.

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
is labelled an estimate. Owners and command lines come from one
`ps -axo pid=,user=,command=` per sample. As root only, a background
goroutine runs `powermetrics --samplers gpu_power -n 1 -i 1000` and the
latest `GPU Power: N mW` line becomes `power_watts`; a slow or failing
powermetrics never delays a sample, it just leaves the value `null`.

**Linux, amdgpu.** sysfs under `/sys/class/drm/cardN/device`:
`gpu_busy_percent`, `mem_info_vram_{used,total}`,
`mem_info_gtt_{used,total}`, and `hwmon*/temp1_input`,
`hwmon*/power1_average` (or `power1_input`).

**Linux, per-process and Intel.** The DRM fdinfo interface: for every fd of
every readable process, `/proc/<pid>/fdinfo/<fd>` lines `drm-driver`,
`drm-pdev`, `drm-client-id`, `drm-engine-<name>: <ns> ns` (i915, amdgpu),
`drm-cycles-<name>` / `drm-total-cycles-<name>` (xe) and `drm-total-*` /
`drm-memory-*` (amdgpu's `cpu` region is left out: it is buffers sitting in
plain system memory, and counting it made one process appear to hold more
than the whole GPU had in use). Owner and command line come from
`/proc/<pid>/status` and `/proc/<pid>/cmdline`, which are world-readable.
Clients are deduplicated by device and `drm-client-id`. A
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
running, including full command lines. It listens on loopback unless told otherwise, rejects non-`GET`
requests, sends no CORS headers, and, while bound to loopback, refuses
requests whose `Host` header is not a loopback name (DNS rebinding). If you
bind it to a routable address, put it behind a firewall or an authenticating
reverse proxy. See [SECURITY.md](SECURITY.md).

## License

MIT. Copyright (c) 2026 Jordan Koch. See [LICENSE](LICENSE).

## Help wanted

Windows and NVIDIA each have outside reports now (an RTX 5090 on Windows, a unified-memory DGX Spark on Linux), but both are thin: no Windows numbers have been checked against another tool, and no AMD or Intel GPU has been tried on Windows. If you have either, run `gputop --json` and the live display and open an issue with what looks wrong. Pull requests are welcome, for those two platforms most of all; other ideas on the list are a multi-node view over several `gputop serve` endpoints, a built-in load generator and alert thresholds.
