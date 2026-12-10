# UPD-04 — a release that is not ready for this server waits calmly

Status: BUILT v1.70.2 (2026-12-06). Follows UPD-03 (v1.68.2), which refuses to start an update when the server's
panel image for the release is not readable yet.

## Problem
On a server whose panel runs an image prepared elsewhere (PANEL-01 state `panel_image`), a release is published
before its image for that server exists. Settings → Update listed it as a new release; starting it stopped with a
red error ("the panel image for v1.70.1 is not available yet"). Nothing broke, but the person saw an error for
something that only needed time.

## As built
- The agent marks a newer release `waiting` when `docker manifest inspect <panel_image>:<tag>` fails with the
  server's own registry login (the same check as UPD-03).
- Cache per tag: a readable image is kept for good; a missing one is asked again after 5 minutes, or at once with
  **Check again** (`fresh=1`). At most 3 registry calls per listing (newest first), 15 s each; a release past that
  stays offered and the start still checks it (UPD-03).
- No registry call while an update or its backup runs (the page polls during a run).
- The page: pill **New release being prepared**, a blue note "vX is published and is still being prepared for this
  server…", the release notes with a "being prepared" pill, and only ready releases in the install form. No error.
- The start refusal (UPD-03), still possible by a direct POST or a race, now reads as a wait, not a failure.
- A server that builds the panel itself (`panel_image` empty or `none`) makes no call and sees no change.

## Tests
Agent `TestUpdateInfoWaiting` (own build: no call; missing image waits, cached, Check again re-asks only the missing
one, running update: no call), `TestStartUpdatePanelImage` (new wording). Panel `TestUpdatePageWaiting` (en/id, not
offered, no error pill, mixed ready + waiting).

## UPD-05 (v1.73.2): releases included in a newer one
One image of a release carries every earlier release's changes. `markWaiting` now walks the newer releases newest
first; once one image is readable (known or just checked), every older newer release gets `In` = that tag, is not
`Waiting` and costs no registry call. The page lists such a release in the notes with the pill "included in v…" and
does not offer it (installing the newest brings it). Tests: agent `TestUpdateInfoWaiting` (older image missing,
newer ready: `In` set, one registry call), panel `TestUpdatePageWaiting` (en/id: not waiting, not offered, notes
shown).
