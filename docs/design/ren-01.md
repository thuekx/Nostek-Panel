# REN-01 — repository renamed to Nostek-Panel

Status: BUILT v1.66.0 (2026-12-04). Decision REN-1 (register).

## What
The repository `thuekx/docker-panel-VPS` is renamed to `thuekx/Nostek-Panel`, so its name matches the product.
GitHub redirects the old name (web, `git fetch`, API) as long as no new repository takes the old name; a repository
named `thuekx/docker-panel-VPS` must therefore never be created again.

This release stops depending on that redirect:
- Settings → Update reads the release list from `api.github.com/repos/thuekx/Nostek-Panel/releases` and fetches a
  release from `https://github.com/thuekx/Nostek-Panel.git` (`agent/internal/sites/update.go`).
- The host scripts fetch from the new address: INST-01 (`nostek-install.sh`), UPD-01 (`nostek-update.sh`), PANEL-01
  (`panel-01-core.sh`), SITE-01 (`site-01-agent.sh`); new rev, new sha in each `*.lock`.
- The Help pages link to the new address; the image labels `org.opencontainers.image.source` name it.
- README and the install guide pin the installer at `v1.66.0` under the new address.
- Go module paths: `github.com/thuekx/nostek-panel/panel` and `github.com/thuekx/nostek-panel/agent` (lower case,
  like other Nostek modules). Programs that import the panel (`panel/app`, `panel/ext`) switch their imports when
  they pin v1.66.0 or later; their current pins keep building through the redirect.

## Order
1. Rename the repository in GitHub (Settings → General → Repository name). Servers on v1.65.0 or older keep
   updating through the redirect.
2. Merge this change, publish v1.66.0, install it from Settings → Update.

## Tests
`go build`, `go vet`, `go test` in `panel` and `agent`; shellcheck and the package harnesses of the four scripts
(the SITE-01 harness clones its Node test app from the repository the check runs in, `HARNESS_NODE_GIT_REPO`).
