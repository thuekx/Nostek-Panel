# GRP-02 — disk limit per website group

Status: BUILT v1.56.0 (2026-12-02). Builds on GRP-01 (website groups) and QUOTA-01 (ext4 project quota on `/`).

## What
A website group can now also limit the **disk space of its websites together**: `disk_mb` next to CPU, memory and
processes (0 = no disk limit). It counts everything under each website's folder `<data>/sites/<id>`: files, uploads,
the website's own database (`./db`), backups kept with it. A website that reaches the limit cannot write more (the
write fails with "Disk quota exceeded"); reading, and the other groups, go on as before.

- Only programs without `CAP_SYS_RESOURCE` are held to the limit, which is every website: Docker does not grant
  it and native PHP-FPM pools run as their own user. The agent itself (root) can still write, so a backup, restore
  or update never stops half way; the website is then over its limit until files are removed or the limit is raised.
- Native websites: their files count; their database lives in the server's shared MariaDB and does not count.
- Without project quota on the server (QUOTA-01 not run) a group works as before; `disk_mb` > 0 is refused with
  "disk limits need project quota on this server (host step QUOTA-01)". `disk_used_mb` is -1 then.
- Bounds: 0, or 256 MB to 64 TB.

## How
- Each group gets an ext4 project id the first time quota is on for it: 4200001, 4200002, … (QUOTA-01's own test
  uses 4190001), kept in `<data>/group-projects.json`. A deleted group's limit is cleared and its id is free again.
- `chattr -R +P -p <id> <data>/sites/<site>` puts every file of a website into its group's project; the inherit
  flag (`+P`) makes new files and folders take it too. Out of a group: `chattr -R -P -p 0`. Symbolic links are
  skipped by chattr; sockets and pipes (no data) may fail without stopping the change.
- `setquota -P <id> 0 <disk_mb × 1024> 0 0 /` sets the hard limit (0 = none). `repquota -P -n /` gives the use.
- Order: a website's files move into the project before its containers move into the slice, and back if that
  fails. Every change of a group's limits puts the files of its websites into the project again, which also catches
  files a restore or copy brought in without it.
- Agent API: `PUT /v1/groups/{name}` takes `disk_mb`; `GET /v1/groups` shows `disk_mb` and `disk_used_mb`.
  `panel/ext`: `GroupLimits.Disk`, `Group.DiskUsed`.
- Host programs the agent may run, added: `chattr`, `setquota`, `repquota`, `quotaon` (`quotaon -Pp /` tells
  whether project quota is on).

## Tests
Agent unit tests: refused without quota and no quota tool used then; bounds; project ids (one per group, a freed one
given again); website files into and out of the project; limits set and changed (files tagged again); disk use from
`repquota`; a failed `chattr` keeps the website out of the group and its compose file unchanged; a failed `setquota`
puts the previous limits and slice unit back; chattr output with only sockets is accepted. Panel test: the host
passes `disk_mb` and reads `disk_used_mb`. Four new site-01 mutants (files not tagged, limit never set, website moved
without its files, two groups sharing one id), all killed.
