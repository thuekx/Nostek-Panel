# PIMG-01 — run a panel image built elsewhere

Status: BUILT v1.62.0 (2026-12-03). Builds on PANEL-01 (core stack) and EXT-01 (the panel as a Go library).

## Why
A program built on the panel (EXT-01) ships its own panel binary: the panel plus its extension, built from the same
panel commit. Until now PANEL-01 always built `nostek/panel:v<release>` on the host from the source, so such a program
had no way to run on a server that is installed and updated the usual way.

## What
PANEL-01 `APPLY` and `UPDATE` take `--panel-image REPO|none`:

- `REPO` is an image repository without a tag (for example `registry.example.com/team/panel`). Instead of building,
  PANEL-01 pulls `REPO:v<release>` (release from the `VERSION` file at `--src-commit`).
- The image must carry the label `id.nostek.panel.revision` equal to `--src-commit`. Another commit, a missing label,
  an image that cannot be pulled or one without a digest stops the step before anything changes: the running
  release keeps running.
- The panel runs by the image's digest (`REPO@sha256:…`), not by its tag, so the tag moving later changes nothing.
- The choice is kept in the PANEL-01 state (`panel_image`) and used by later updates, also the ones started from
  Settings → Update (UPD-01 calls PANEL-01 `UPDATE` with the new commit). `--panel-image none` goes back to building
  the image on the host.
- `UPDATE` on the running commit with a different `--panel-image` switches the image; with the same one it changes
  nothing.

The rest of the stack (edge, socket proxy, data directories, certificates) is unchanged. The image must keep the
panel image's layout (non-root user 65532, read-only root filesystem, the same entry point and health check).

## Order of a release
For a server that runs such an image, `REPO:vX.Y.Z` must be pushed before the server updates to vX.Y.Z. If it is
missing, the update stops at the panel step and UPD-01 puts the previous release back (agent and panel).

A private registry needs `docker login` for root on the host once; PANEL-01 never handles registry credentials.

## Tests
`packages/panel-01/tests/harness.sh`, section PIMG-01, with a local registry (`registry` by digest on
127.0.0.1:5000): repository that is not valid refused; the option with `VERIFY` refused; an image built on another
commit refused (the built image keeps running); a repository that cannot be pulled refused; the pulled image runs by
digest and the choice is kept; an `UPDATE` on the same commit keeps it; `none` goes back to the built image.
`mutants.sh`: the commit check removed is caught (8/8).
