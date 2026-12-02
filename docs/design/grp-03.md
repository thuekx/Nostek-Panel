# GRP-03 — CPU time per website group

Status: BUILT v1.58.0 (2026-12-02). Builds on GRP-01 (website groups).

## What
A website group now also reports the **CPU time its websites used**, so a program built on the panel can show CPU
use over time next to memory and disk. Nothing new appears in the panel by itself: groups are made only by
programs built on the panel (`panel/ext`).

- Agent: `GET /v1/groups` gives `cpu_usage_usec` for every group, the CPU time in microseconds since the group's
  slice started (-1 when unknown, e.g. nothing runs in it yet).
- `panel/ext`: `Group.CPUUsec`. Two readings a while apart give the CPU share in between:
  `(b.CPUUsec - a.CPUUsec) / elapsed µs × 100` = percent of one core. A smaller second reading means the slice
  started again (server or group restarted): start counting anew.

## How
- `usage_usec` from the slice's `cpu.stat` (`/sys/fs/cgroup/npgroup.slice/npgroup-<name>.slice/cpu.stat`),
  read on every list, like `memory.current` for memory in use. No history is kept by the panel.

## Tests
- `agent/internal/sites/groups_test.go`: -1 without `cpu.stat`, the value of `usage_usec` with it.
