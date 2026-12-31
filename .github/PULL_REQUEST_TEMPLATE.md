## What and why

## How it was tested

- [ ] `make test` passes (go vet + go test)
- [ ] `make vet cross` passes (all five targets, no cgo)
- [ ] New parsing code has a fixture test in a file without build tags
- [ ] Run on real hardware: (say which platform and GPU, or "not run")

## Checklist

- [ ] No new dependency (or the PR explains why one is needed)
- [ ] Needs no root; anything unavailable is reported in `notes`, not hidden
- [ ] JSON field names unchanged, or the README schema is updated
- [ ] No hostnames, IP addresses, home-directory paths, e-mail addresses or
      credentials in code, fixtures or docs
- [ ] Anything new served over HTTP is read-only and documented in SECURITY.md
