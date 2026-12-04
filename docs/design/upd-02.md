# UPD-02 — "update in progress" page instead of a certificate error

Status: BUILT v1.67.0 (2026-12-04; roadmap 16, decision UPD-2). Follows UPD-01 (update from Settings → Update).

## Problem
During an update the panel container is stopped and created again (PANEL-01 `UPDATE`, also on a roll-back). The
panel's edge router comes from the container's Docker labels, so while the container is gone the edge has no router
for the panel's domain and answers with its own default (self-signed) certificate. Browsers show "invalid
certificate name"; with HSTS on the panel domain they do not even allow continuing. A person opening the panel in a
new tab during an update thinks the server is broken.

## Design
- **Responder** `maint` in the core stack: the catalogue's pinned nginx (already on the server), user 101, read-only
  root, no capabilities, `/tmp` in memory, config `core/maint/nginx.conf`, page and status read-only from
  `<data>/edge/maint/`. Never recreated by a panel update, so it is there before the panel goes away.
- **Fallback route** on its own Docker labels: `Host(<panel domain>)`, entry point `websecure`, the same certificate
  resolver (`le`), priority 1. While the panel container runs, its own router (default priority = rule length) wins;
  while it is gone, the fallback answers with the panel's valid certificate.
- **Answers**: everything is HTTP 503 with `Retry-After: 10`, `X-Nostek-Maint: 1`, `Cache-Control: no-store` and a
  strict CSP, the body being the page; `/.nostek-maint/status.json` is the update's status; `/maint-healthz` (204) is
  its health check. Other names never reach it.
- **Page** `index.html` (Indonesian or English from the browser's language, light/dark): "The panel is being
  updated", from/to release, the current step (1/4 fetch … 4/4 check, R1–R3 roll-back) and the start time in the
  server's zone; without a running update "The panel is starting". Every 3 s it asks the same address: once the
  answer no longer carries `X-Nostek-Maint`, the panel is back and the page reloads.
- **Status file** `status.json`: written by UPD-01 at every step and at the end (atomic, 0644): phase, from, to, step,
  started, zone; each value cut to `[A-Za-z0-9._/+-]`, 40 characters. Never a log line, a path or a secret.
- **No full stop on update**: PANEL-01 `UPDATE` no longer runs `docker compose down` before the swap; preflight runs
  with the stack up and `compose up` recreates only what changed (panel, waf, sftp). The edge keeps serving the
  websites and the fallback route during the whole update. A roll-back still restores the previous stack whole.
- **Settings → Update page**: a status answer that is not its JSON (sent to sign in again after the restart, or the
  update page) reloads the page; after 90 s without an answer it offers a **Reload the page** button.

## Packages and tests
New revs of PANEL-01 (installs the page and config, waits for `maint`, no `down` on update) and UPD-01 (writes
`status.json`); new shas in their locks. PANEL-01 harness: responder healthy and read-only; panel stopped → its
domain answers 503 with the page and the status file, another name does not; panel started → its own pages again;
an update keeps the same edge container. Mutant: putting `down` back into UPDATE is caught. UPD-01 harness: the
status file holds exactly the six fields and the result.

## Also in v1.67.0: SHOW-PW-1
Every `input[type=password]` in the panel (and in programs built on it, which use the same script) gets an eye
button: show / hide, `aria-pressed`, labels from the locales (`pw.show`, `pw.hide`), back to hidden when the form is
sent. A field with `data-no-eye` is left alone.
