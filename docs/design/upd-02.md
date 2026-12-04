# UPD-02 — "update in progress" page instead of a certificate error

Status: PLANNED (roadmap 16, decision UPD-2, 2026-12-04). Follows UPD-01 (update from Settings → Update).

## Problem
During an update the panel container is stopped and created again (PANEL-01 `UPDATE`, also on a roll-back). The
panel's edge router comes from the container's Docker labels, so while the container is gone the edge has no router
for the panel's domain and answers with its own default (self-signed) certificate. Browsers show "invalid
certificate name"; with HSTS on the panel domain they do not even allow continuing. A person opening the panel in a
new tab during an update thinks the server is broken.

## Design
- **Fallback router** in the edge's file provider (`<data>/edge/dynamic/panel-maint.yml`, written by PANEL-01 with
  the panel domain): `Host(<panel domain>)`, entry point `websecure`, the same certificate resolver (`le`) and the
  lowest priority (1). While the panel container runs, its own router (longer rule, higher priority) wins; while it
  is gone, the fallback answers with the panel's valid certificate. No certificate error any more.
- **Maintenance responder** `maint`: a small static web server in the core stack (pinned by digest, non-root,
  read-only, no network access except the edge network), serving only `<data>/edge/maint/` read-only. Always on,
  so it is there before the panel goes down.
- **Page** `index.html` (Indonesian + English, the panel's look, light/dark): "The panel is being updated", the
  release being installed, the current step (1/4 fetch, 2/4 agent, 3/4 panel, 4/4 check, or roll-back R1–R3) and
  the time it started (WIB / the server's zone). It reads `status.json` every 3 s and opens the panel again by
  itself when the panel answers. Answers HTTP 503 with `Retry-After`, so monitors never count it as up.
  When no update runs (panel down for another reason) it says "The panel is starting or temporarily unavailable"
  instead.
- **Status file** `status.json`: written by UPD-01 (`nostek-update.sh`) next to its own status at every step:
  phase, from and to release, step, started. Only these fields; no log lines, no paths, no secrets.
- Websites are not touched: the fallback router matches the panel domain only.

## Packages
New revs of PANEL-01 (writes the fallback router, starts `maint`) and UPD-01 (writes `status.json`); new shas in
their locks. Harness: stop the panel container, the panel domain still answers with the real certificate and the
503 page; start it, the panel answers again; `status.json` holds no field beyond the list above.
