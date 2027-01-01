---
name: Bug report
about: A wrong number, a crash, or a terminal left in a bad state
labels: bug
---

**What happened**

**What you expected**

**How to reproduce**

**Environment**
- `gputop version`:
- OS and version (and kernel on Linux):
- GPU and driver (amdgpu, i915, xe, NVIDIA, Apple silicon, ...):
- Running as root or with `--sudo`? yes / no
- Terminal (for display problems): 

**Output of `gputop --json`**
(Replace the hostname and any process names you would rather not share.)

```json
```

**On Linux, output of `gputop debug`** (with `--sudo` if the problem only
shows as root). It prints the raw fdinfo lines the numbers are computed from.

```
```

**If a number looks wrong, what does the system say?**
For example `cat /sys/class/drm/card0/device/gpu_busy_percent`, `nvidia-smi`,
or Task Manager's GPU graph over the same few seconds.

**Security**
If this could be a security problem, do not file it here: see SECURITY.md.
