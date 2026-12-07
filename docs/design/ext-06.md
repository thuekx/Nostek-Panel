# EXT-06 — program files in server backups

Status: BUILT v1.73.0 (2026-12-07). Extension point, follows BAK-02 (server backup) and BAK-04 (restore from the
panel).

## Problem
A program built on the panel (panel/ext) can keep its own data next to the panel's database, for example its own
SQLite file. A server backup held only `panel.db` and `alerts.key`, so a restore on a new server brought back the
panel's accounts but not that program's data.

## Hook
`ext.Extensions.BackupFiles func(dir string) ([]string, error)`:
- called by the panel just before every server backup: made by hand, on schedule (BackupTick) and the backup before
  an update; the panel first writes its own database copy, then empties `<panel data>/server-backup-ext/` and calls
  the hook with it;
- the extension writes consistent copies there (a SQLite database: `VACUUM INTO`) and returns their names;
- names: `^[a-z0-9][a-z0-9._-]{0,63}$`, at most 16, never `panel.*`, `alerts.key`, `*-wal`, `*-shm`, `*-journal`,
  the panel's copies (`server-backup.db`, `update.db`) or restore leftovers; each must be a regular file in dir;
- an error or a bad name stops the backup before the agent is asked (the copies are removed); nil = unchanged.

## Backup file
- Entries `ext/<name>` after `panel/…`, the manifest lists them in `ext`. The check refuses a listed file that is
  missing, a file that is not listed, more than 16, and any name the rule above refuses.
- The agent removes `server-backup-ext/` after the backup, whether it worked or not, so no stale copy rides along.

## Restore
- Panel and installer (`--restore`) both go through `restorePanel`: the files replaced are the panel's and, for each
  extension file, the file and its SQLite side files; they are moved aside with `.before-restore-<WIB time>`, the
  backup's copies written next to `panel.db` (owned by the panel user), and old side files removed.
- If the panel is not healthy after the restore, everything moved aside is put back, extension files included.
- The restore summary lists the files under "Also replaced".

## Tests
Agent `TestServerBackupExtensionFiles` (in the file, sealed, restored, moved aside, put back; forbidden names stop the
backup and leave no file), `TestCheckServerBackupExtensionFiles`. Panel `TestServerBackupExtensionFiles` (fresh
folder, stale copy removed, bad names, missing file and an error stop before the agent), restore summary shows the
file.
