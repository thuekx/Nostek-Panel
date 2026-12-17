# EXT-07 — websites filled from an uploaded archive

Status: BUILT v1.74.0 (2026-12-11). Extension point, built on MIG-01 (WordPress migration) and BAK-01 (website
backups).

## Problem
A program built on the panel (panel/ext) that moves whole hosting accounts to the panel needs to make several
websites and fill each one from one backup file: a cPanel full backup holds the main, addon and sub domains of an
account, their document roots and their databases. MIG-01 fills one existing WordPress website from its own upload,
so an account with five websites would need the same archive five times, and plain PHP and static websites could not
be filled at all.

## Agent
- `POST /v1/imports` (octet-stream, at most 20 GB, disk guard keeps 1 GB free) stores the archive in
  `<data>/imports/<id>/archive` and starts its scan in the background; at most 4 archives wait at once, each is
  removed after a day. `GET /v1/imports/{id}` reads it (`scanning`, `ready` with the scan, `failed` with the reason),
  `POST /v1/imports/{id}/drop` removes it.
- The scan reads the archive once with the MIG-01 reader (zip, tar, tar.gz, a nested `homedir.tar`; names leaving
  the archive refused, at most 1 000 000 entries). It finds:
  - a cPanel backup's `userdata/<domain>` files (not `main`, `cache`, `*_SSL`, `*.cache`, `*.json`, `*.yaml`):
    `servername` and `documentroot`; `/home*/<user>/<path>` becomes `<top>/homedir/<path>` in the archive;
  - every WordPress folder (`wp-includes/version.php` with a `wp-config.php`), with its version and the dump its
    `DB_NAME` names;
  - for each folder: `wordpress`, `php` (a `.php` file below it), `static`, or `empty` (no file below it);
  - without userdata and WordPress: the one top folder that holds everything, else the archive's top;
  - every `.sql` / `.sql.gz` dump, and `CONTACTEMAIL` from `cp/<user>`.
- `POST /v1/sites/{id}/fill` `{import, root, dump, skip}`: root must be one of the scan's folders (not `empty`),
  dump one of its dumps, skip at most 16 folders inside root.
  - WordPress website: the archive is hard-linked (else copied) into the website's migrate folder and the MIG-01
    backup way runs with that root, the chosen dump (else the one `DB_NAME` names) and the folders left out.
  - Plain PHP and static website: job `import`: before-migrate backup, files of root (minus skip) into a staging
    folder with the MIG-01 rules (owned by the website, rwx bits only, links kept, no devices), the dump through
    the MIG-01 SQL filter (no `CREATE DATABASE`, `USE`, `DEFINER`) into the website's emptied MariaDB database, then
    the files swapped in as a backup restore does. A dump for a website without a MariaDB database is refused.
  - Other kinds of website are refused. The staged archive stays for the next website.

## Extension point
`ext.Host` gains `CreateSite(ctx, by, NewSite)` (WordPress, plain PHP or static; PHP version defaults to the
panel's), `Job`, `NewImport`, `Import`, `DropImport` and `FillSite(ctx, by, site, ImportFill)`. `by` is the user the
extension acts for: that user may follow the job page, and the audit log names it (`site.create`, `site.import`).
`CheckCreate` and `OnSite` are not called for websites an extension makes: it decides itself. Ids are checked in the
panel before the agent is asked.

Uploads: an extension route marked `Upload` (POST only) takes a streamed `multipart/form-data` body. The panel signs
the user in as for every page, checks the form's first field `csrf` without reading the rest (the panel's own
uploads work the same way), allows 40 GB and 12 hours, and the handler reads the remaining parts with
`Host.Upload(r)`, for example to pass the archive part to `NewImport`. A multipart body to any other route, or
without `csrf` first, answers 403.

## EXT-08: DirectAdmin backups (v1.77.0)
- The MIG-01 reader also reads `.tar.zst` (zstd, as DirectAdmin can write), for **Migrate** way 2 and this scan;
  **Migrate** accepts `.tar.zst` files.
- The scan reads a DirectAdmin user backup: `backup/<domain>/domain.conf` gives a domain with the folder
  `domains/<domain>/public_html`; `backup/<domain>/subdomain.list` gives `<sub>.<domain>` with
  `domains/<domain>/public_html/<sub>`; `email=` of `backup/user.conf` is the contact e-mail; the dumps
  `backup/<db>.sql` are found as every dump. Domain and subdomain names must be plain host names; a `backup/`
  folder inside a `domains/` folder (a website's own files) is not read as a domain.
- Tests: scan of a DirectAdmin account as `.tar.gz` and `.tar.zst` (WordPress main domain, static subdomain inside
  it, plain PHP second domain, a bad subdomain name, a stray layout inside a website, e-mail, dumps), fill of the
  WordPress website from the `.tar.zst` with the subdomain folder left out.

## Not in this step
E-mail, DNS zones, cron jobs and certificates of the source (the program says what is left
behind), and an export of a website for another server.

## Tests
Agent: scan of a cPanel account (WordPress main domain, plain PHP addon inside it, static subdomain, a missing
document root, contact e-mail), plain archives, staging limits and expiry, fill of a plain PHP website (files, folder
left out, dump loaded without `USE`, before-migrate backup, archive kept), a static website (dump refused), a
WordPress website (MIG-01 checks, addon folder left out); API routes. Panel: upload routes (csrf first, wrong or missing csrf, a route without Upload, no sign-in), the Host calls, refused ids, who may follow the jobs
and audit entries.
