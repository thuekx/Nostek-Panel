# EXT-03 — server identity for programs built on the panel

Status: BUILT v1.63.0 (2026-12-04). Builds on EXT-01 (extension points) and PIMG-01 (panel image built elsewhere).

## Why
A program built on the panel may need to recognise the server it runs on, for example to tie a licence to one
server. Inside the panel container the host name is the container's own and changes when the container is created
again, and the host's `/etc/machine-id` was not visible.

## What
`deploy/core/compose.yml` mounts the host's `/etc/machine-id` read only at the same path in the panel container.
The panel itself does not read it; nothing new appears in the panel. The file holds no secret (a random id made at
install time) and cannot be changed from the container.

## Tests
The packages workflow checks the compose file (`docker compose config`) and runs the PANEL-01 harness, which starts
the stack with this mount.
