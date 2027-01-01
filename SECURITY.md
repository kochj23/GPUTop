# Security Policy

## Reporting a vulnerability

Please report security problems privately through GitHub's
"Report a vulnerability" button on the repository's Security tab (private
vulnerability reporting), not in a public issue. Include the gputop version,
the platform, and steps to reproduce. You should get a first answer within a
week.

Only the latest release is supported with fixes.

## What gputop does and does not do

- It needs no root and no setuid bit. Do not install it setuid. Running it
  as root is optional and only adds data (see below).
- It reads GPU statistics from the operating system (`ioreg`, sysfs, procfs
  fdinfo, `nvidia-smi`, Windows performance counters and registry). It writes
  nothing except its own output.
- It runs external programs with fixed arguments and a timeout, never
  through a shell: `ioreg`, `ps` and (as root only) `powermetrics` on macOS,
  by absolute path; `nvidia-smi` where it is found on `PATH`. Nothing from
  the network or from another process's data becomes part of a command.
- Process command lines are chosen by the processes themselves. Control
  characters in them (escape sequences included) are replaced by spaces
  before they are printed or served.

## Running as root and `--sudo`

Root lets gputop read every user's GPU clients on Linux and GPU power on
macOS. `--sudo` is a convenience for that and nothing more:

- It replaces the gputop process with `sudo -- <path> <arguments>`, where
  `<path>` is the absolute, symlink-resolved path of the binary that is
  already running and the arguments are the original ones minus `--sudo`,
  passed as an argument vector. No shell is involved, and `--` keeps sudo
  from interpreting any of them.
- gputop never reads, stores or forwards a password. sudo owns the terminal
  and applies its own policy: whether to prompt, whom to allow, which
  environment variables survive. gputop sets none of that.
- The usual sudo caveat applies: you are running that binary as root. If it
  lives somewhere another user can write to, so can they. Install it
  root-owned (for example in `/usr/local/bin`) before using `--sudo`
  routinely.
- As root on a multi-user machine, the output covers every user's processes,
  command lines included. That is the point, and also something to remember
  before pasting it anywhere.
- `gputop serve --sudo` is refused unless the address is loopback. A root
  daemon on a network address is the operator's decision and has to be made
  explicitly, by starting gputop as root without `--sudo`. Everything in
  "The HTTP API" below applies with more force then: the API has no
  authentication, and as root it describes all users' processes.
- The powermetrics path on macOS (root only) is fixture-tested and has not
  been run on hardware.

## The HTTP API

`gputop serve` is a read-only, unauthenticated API:

- It binds to `127.0.0.1:9400` unless `--addr` says otherwise, and warns on
  stderr when the address is not loopback.
- Only `GET` is accepted. No request body is read. Server read, write and
  idle timeouts are set.
- No CORS headers are sent, and while bound to loopback, requests with a
  non-loopback `Host` header are refused, so a web page cannot read the API
  through the browser.
- The responses include the hostname and the names, owners, pids and full
  command lines of processes using the GPU. Command lines can contain
  secrets that were passed as arguments. If that is sensitive on your machine, keep the daemon on
  loopback. To expose it, use a firewall or a reverse proxy that
  authenticates and terminates TLS; gputop does neither.

## Dependencies

The standard library plus `golang.org/x/term` and `golang.org/x/sys`, pinned
in `go.sum` and watched by Dependabot.
