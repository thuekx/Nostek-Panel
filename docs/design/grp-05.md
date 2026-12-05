# GRP-05 — limit hits per website group

Status: BUILT v1.70.0 (2026-12-06). Builds on GRP-01 (website groups), GRP-03 (CPU time) and GRP-04 (disk speed and
file count).

## Why
A group's limits hold its websites back quietly: a website that needs more memory gets memory freed or a process
stopped, a busy one gets less CPU, one with too many processes cannot start another. Without a record, the person
running the websites sees only "slow" or "error 500" and cannot tell that a limit was the cause. A program built on
the panel that hosts other people needs to see when and how often each group ran into its limits, to show it to the
person and to suggest a bigger plan.

## What
- Agent `GET /v1/groups` gives five more counters per group, read from the group's slice in cgroup v2, each -1 when
  unknown (nothing runs in the slice yet, or the controller is off):
  | Field | Source | Meaning |
  |---|---|---|
  | `memory_max_events` | `memory.events` `max` | memory reached `MemoryMax` and had to be freed |
  | `oom_kills` | `memory.events` `oom_kill` | a process was stopped for lack of memory |
  | `cpu_throttled` | `cpu.stat` `nr_throttled` | periods in which CPU was held back at `CPUQuota` |
  | `cpu_throttled_usec` | `cpu.stat` `throttled_usec` | how long CPU was held back |
  | `tasks_max_events` | `pids.events` `max` | a new process or thread was refused at `TasksMax` |
- The counters grow from when the slice started. Two readings a while apart give the hits in between; a smaller
  second reading means the slice started again (count from 0).
- `panel/ext`: `Group.Hits` of type `LimitHits{MemoryMax, OOMKills, CPUThrottled, CPUThrottledUsec, TasksMax}`.
- Not counted: disk speed (the kernel keeps no counter of time held back by an IO limit; the group's
  `io_read_bytes` and `io_write_bytes` show the speed) and disk space and files (a program compares
  `disk_used_mb` and `inodes_used` with the limits itself).

Nothing new appears in the panel by itself: groups are made only by programs built on the panel.

## Tests
`agent/internal/sites/groups_test.go` (`TestGroupIO`): -1 without the files, values from `memory.events` and
`cpu.stat`, -1 for a missing `pids.events`. `panel/internal/web/ext_test.go`: the counters come back through
`panel/ext`.
