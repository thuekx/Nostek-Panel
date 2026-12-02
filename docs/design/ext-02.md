# EXT-02 — trash for programs built on the panel

Status: BUILT v1.59.0 (2026-12-03). Builds on EXT-01 (extension points).

## What
Programs built on the panel (`panel/ext`) can now see the panel's trash and bring a website back from it, as an admin
can on the Websites page. Nothing new appears in the panel by itself.

- `Host.Trash(ctx)`: the deleted websites that can still be restored (`TrashedSite`: the website, its trash `Entry`,
  when it was deleted and when it is removed for good).
- `Host.RestoreSite(ctx, entry)`: brings the entry back (files, database, settings) and returns the website's id;
  it fails when a website with that id exists again. A malformed entry never reaches the agent.
- `Host.DeleteSite` now says what it always returned: the trash entry, not a job id.

## How
The agent's own `GET /v1/trash` and `POST /v1/trash/{entry}/restore`, as used by the Websites page.

## Tests
`panel/internal/web/ext_test.go` `TestExtensionTrash`: list, restore, malformed entries refused before the agent.
