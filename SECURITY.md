# Security Policy

## Reporting a vulnerability

Please report security problems privately through GitHub's
"Report a vulnerability" button on the repository's Security tab (private
vulnerability reporting), not in a public issue. Include the gputop version,
the platform, and steps to reproduce. You should get a first answer within a
week.

Only the latest release is supported with fixes.

## What gputop does and does not do

- It needs no root and no setuid bit. Do not install it setuid.
- It reads GPU statistics from the operating system (`ioreg`, sysfs, procfs
  fdinfo, `nvidia-smi`, Windows performance counters and registry). It writes
  nothing except its own output.
- It runs two external programs when present, `ioreg` (by absolute path) and
  `nvidia-smi` (found on `PATH`), with fixed arguments and a timeout. Nothing
  from the network or from another process's data is passed to a shell.

## The HTTP API

`gputop serve` is a read-only, unauthenticated API:

- It binds to `127.0.0.1:9400` unless `--addr` says otherwise, and warns on
  stderr when the address is not loopback.
- Only `GET` is accepted. No request body is read. Server read, write and
  idle timeouts are set.
- No CORS headers are sent, and while bound to loopback, requests with a
  non-loopback `Host` header are refused, so a web page cannot read the API
  through the browser.
- The responses include the hostname and the names and pids of processes
  using the GPU. If that is sensitive on your machine, keep the daemon on
  loopback. To expose it, use a firewall or a reverse proxy that
  authenticates and terminates TLS; gputop does neither.

## Dependencies

The standard library plus `golang.org/x/term` and `golang.org/x/sys`, pinned
in `go.sum` and watched by Dependabot.
