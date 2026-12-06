# Restore a server backup from the panel (BAK-04)

Status: BUILT v1.72.0 2026-12-06. Roadmap slot 17f. Decision BAK-4 (2026-12-06 22:19 WIB): both ways stay. The
terminal restore (installer `--restore`, [bak-02.md](bak-02.md)) is unchanged; next to it, a freshly installed panel
can restore a server backup itself. User guide: [docs/guides/server-backup.md](../guides/server-backup.md).

## Flow
1. Install the panel as usual; create the first admin with the setup link. The setup page points to the restore.
2. **Settings → Server backup → Restore a server backup**, three numbered steps:
   1. **Bring the file here**: upload the `.npbk` file (streamed through the panel to the agent, never parsed into
      memory), or pick a backup destination (S3 or SFTP, BAK-03) and fetch one of the server backups listed there
      (job `server-fetch`). The file waits in `<data>/server-restore-in/incoming.npbk` (root only, 0700/0600). A file
      that does not start like a sealed server backup (`NPBK1`/`NPBK2`) is refused at once and not kept.
   2. **Check it with its passphrase** (job `server-check`): the agent reads the whole file as the installer does
      (`CheckServerBackup`: passphrase, every chunk, every entry the manifest names). Nothing changes. When it opens,
      the passphrase is kept **in the agent's memory only** for 30 minutes (`RestoreHold`) with the file's size and
      time, so the restore can start without typing it again. A changed file, an agent restart or the 30 minutes
      drop it.
   3. **Read what changes, then restore**: a plain summary (APPROVAL-SUMMARY-1: what, NEW / REPLACED / SKIPPED /
      DELETED, for whom, impact, undo) with the websites of the backup in the technical details below; a tick box, the
      account password and the panel's confirmation window (red) start job `server-restore`.
3. The restore needs a server **without websites** (nothing is overwritten) and a panel **at least as new** as the
   one that made the backup (its database must not be newer than the code). Both are shown as reasons and the button
   stays off.

## The restore job (`server-restore`, agent)
- One job, holding the agent's change lock: steps `websites` (the same code as `server-restore sites`, BAK-02:
  Docker websites come back, native websites are skipped with their backup kept in `<data>/server-restore/<id>/`,
  one failed website does not stop the others), `panel`, `finish`.
- `panel`: the panel container of the core project (compose service `panel`) is stopped; `panel.db`, its SQLite side
  files and `alerts.key` are **moved aside** with the suffix `.before-restore-<WIB time>` (never deleted); the
  backup's database and key are written (uid 65532, 0600); the container starts and must answer healthy within two
  minutes (Docker health check of the panel image). When it does not, the restored files are moved aside as
  `.failed-restore`, the panel's own files are put back and it starts again; the job fails with that message.
- The result (source, old host, when the backup was made, panel release, per website restored / skipped / failed,
  the aside suffix) is kept in `<data>/server-backup/restore-last.json`. It never holds the passphrase. On success the
  waiting file is removed.

## After the restore
- The panel now has the backup's accounts, so the browser's sign-in ends. The job card keeps asking while the panel
  is away and, once the panel sends to sign in, opens `/login?restored=1`, which says to sign in with an admin account
  of the old server (its password and two-step code).
- The audit rows written before the restore are in the replaced database. The first admin who opens the Server
  backup page afterwards writes one `server.restore` row (source, old host, counts) and the agent marks the result as
  noted. The agent's own audit log has every step (`server-restore-upload`, `-fetch`, `-check`, `server-restore`).
- Backup destinations and the schedule are agent files, not part of a server backup: they stay as set on this
  server (a destination added in step 1 to fetch the file keeps working).

## Agent API (local)
| Method | Path | What |
|---|---|---|
| GET | `/v1/server-restore?panel_version=` | waiting file, checked or not, summary plan, reasons that block, running job, last result |
| PUT | `/v1/server-restore/file?name=` | upload (application/octet-stream) |
| POST | `/v1/server-restore/clear` | remove the waiting file, forget the passphrase |
| GET | `/v1/backup-plan/dests/{id}/backups` | server backups at a destination, newest first |
| POST | `/v1/server-restore/fetch` | `{dest, name}` → job `server-fetch` |
| POST | `/v1/server-restore/check` | `{passphrase}` → job `server-check` |
| POST | `/v1/server-restore/start` | `{panel_version}` → job `server-restore` |
| POST | `/v1/server-restore/noted` | the panel wrote the result into its audit log |

## Security
- Every action is on the admin-only Server backup page; starting the restore asks for the account password and a
  tick box, then the confirmation window. Upload and check need the signed-in admin only (they change nothing).
- The passphrase goes from the form to the agent once; it is never in a page, a log, the audit, the result file or on
  disk. It lives in the agent's memory for at most 30 minutes.
- S3 objects are fetched with the destination's stored key (Signature V4, https only); SFTP uses the agent's key and
  the pinned host key (BAK-03). Only names like `nostek-server-YYYYMMDD-HHMMSS.npbk` are fetched.
- Moved aside, never deleted: the panel's own database and key before the restore, and a restored database that did
  not start.

## Tests
Agent: upload refusals (not `.npbk`, not sealed, cut), check with a wrong and the right passphrase, hold expiry and a
changed file, refusals (no check, websites on the server, newer panel), the whole restore on a fresh server (websites,
panel files swapped and kept aside, container stopped then started, result without the passphrase, noted), an
unhealthy panel puts its own files back, fetch from S3 (listing, a non-backup refused without replacing the waiting
file) and SFTP (the `get` line), routes and audit without the passphrase. Panel: page in both languages in every
state, summary and blocked button, actions and their refusals before the agent, upload, the running job card, audit
row after the restore, the sign-in note.

## Not in this step
Restoring onto a server that has websites (merge), restoring only some websites of a server backup, and native
websites (they still need their Linux user and PHP pool first: manual restore as in BAK-02).
