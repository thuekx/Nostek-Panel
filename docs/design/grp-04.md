# GRP-04 — disk speed and file count per website group

Status: BUILT v1.69.0 (2026-12-06). Builds on GRP-01 (website groups), GRP-02 (disk space) and GRP-03 (CPU time).

## Why
A group already shares CPU, memory, processes and disk space. One website that reads or writes the disk without
pause (a backup plugin, a runaway import) can still slow every other website on the server, because the disk is
shared. A program built on the panel that hosts other people needs a disk speed limit per group, as hosting
providers know it from other panels (IO and IOPS limits). They also limit the number of files (inodes): millions of
tiny files (cache, sessions, mail) slow backups and can use up the file system's inodes long before its space.

## What
- Agent: `GroupLimits` gets `io_mbps` (MB per second) and `iops` (operations per second), each for reading and for
  writing, 0 = no limit (as before). Bounds: 1-100000 MB/s, 50-10000000 IOPS.
- The group's slice gets `IOReadBandwidthMax=/ <n>M`, `IOWriteBandwidthMax=/ <n>M`, `IOReadIOPSMax=/ <n>`,
  `IOWriteIOPSMax=/ <n>` in its unit and, at once, on the running slice (`systemctl set-property --runtime`).
  `/` is the root file system, which holds the websites' files and databases (as for GRP-02); systemd finds the
  disk behind it. Back to 0: the unit has no such line and the running slice gets the empty value, which removes it.
- `GET /v1/groups` gives `io_read_bytes` and `io_write_bytes`: the bytes the group's websites read and wrote since
  its slice started, summed over the disks in the slice's `io.stat` (-1 when unknown). Two readings a while apart
  give the speed in between, as `cpu_usage_usec` does for CPU.
- File count: `GroupLimits` gets `inodes` (files and folders of its websites together, 1000-2000000000, 0 = no
  limit). It is the inode hard limit of the group's ext4 project (GRP-02): `setquota -P <id> 0 <kb> 0 <inodes> /`,
  so like `disk_mb` it needs project quota (QUOTA-01) and is refused without it. `GET /v1/groups` gives
  `inodes_used` from `repquota -P -n` (-1 when project quota is off); the files column is read after the block
  grace column, which repquota prints only when the line's first flag is `+`.
- `panel/ext`: `GroupLimits.IOMBps`, `GroupLimits.IOPS`, `GroupLimits.Inodes`, `Group.IORead`, `Group.IOWrite`,
  `Group.InodesUsed`.

Nothing new appears in the panel by itself: groups are made only by programs built on the panel.

## Host
cgroup v2 with the io controller (Ubuntu 24.04 has it; runbook W saw cpu, io, memory and pids). On a disk the
kernel's io controller cannot limit, the limits are accepted by systemd but have no effect; the counters still work.

## Tests
`agent/internal/sites/groups_test.go` (`TestGroupIO`): unit lines and the running slice's properties, removal at 0,
bounds, -1 without `io.stat` and the sum over disks with it. `panel/internal/web/ext_test.go`: the new fields reach
the agent and come back through `panel/ext`. `TestGroupDisk`, `TestGroupDiskWithoutQuota`, `TestParseRepquota`: the
file limit in setquota, its bounds, refusal without quota, files in use with and without the grace column.
