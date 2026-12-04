#!/usr/bin/env bash
# shellcheck disable=SC2034  # RC is read inside eval
# PANEL-01 harness: runs the package against a fake root with stubbed host identity and DNS, and the REAL Docker
# engine (builds the image, starts the core stack on ports 80/443, tests it, removes it again).
# Needs: root, Docker with compose, git, ports 80/443 free. The source is the commit checked out in this repository.
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$(realpath "${1:-$HERE/../panel-01-core.sh}")"
REPO="$(git -C "$HERE" rev-parse --show-toplevel)"
COMMIT="$(git -C "$REPO" rev-parse HEAD)"
TESTS=0; BAD=0; TMP_ALL="$(mktemp -d)"
cleanup() {
  docker rm -f np-test-pub >/dev/null 2>&1
  docker ps -aq --filter label=com.docker.compose.project=nostek-core | xargs -r docker rm -f >/dev/null 2>&1
  docker network rm nostek-edge nostek-panel nostek-ctl >/dev/null 2>&1
  rm -rf "$TMP_ALL"
}
trap 'cleanup; docker rm -f np-test-registry >/dev/null 2>&1; docker rmi -f nostek/panel:v9.9.9 127.0.0.1:5000/team/panel:v9.9.9 127.0.0.1:5000/team/wrong:v9.9.9 >/dev/null 2>&1' EXIT
new_env() {
  cleanup; TMP_ALL="$(mktemp -d)"
  T="$(mktemp -d "$TMP_ALL/t.XXXX")"
  export PANEL01_TEST_ROOT="$T/root" PANEL01_TEST_REPO="file://$REPO" PANEL01_TEST_ACME_CA="https://127.0.0.1:1/directory" PANEL01_CERT_WAIT=5
  mkdir -p "$PANEL01_TEST_ROOT/var/lib/nostek/host-02"
  echo "phase=DONE" > "$PANEL01_TEST_ROOT/var/lib/nostek/host-02/state"
  export PATH="$HERE/stubs:/usr/sbin:/usr/bin:/sbin:/bin"
  export SUDO_USER=testadmin FAKE_HOSTNAME=fake-vps FAKE_LOCAL_IP=198.51.100.7 FAKE_DNS=198.51.100.7; unset FAKE_PUBLIC_IP || true
}
D=panel.example.test
A=(--ack PANEL-01 --expect-ip 198.51.100.7 --expect-host fake-vps --domain "$D")
run() { OUT="$(bash "$SCRIPT" "$@" 2>"$T/stderr" </dev/null)"; RC=$?; }
ok() { TESTS=$((TESTS+1)); if eval "$2"; then echo "PASS t$TESTS $1"; else echo "FAIL t$TESTS $1"; echo "$OUT" | tail -n 25 | sed 's/^/    | /'; BAD=$((BAD+1)); fi; }
has() { grep -q -- "$1" <<<"$OUT"; }
phase() { grep '^phase=' "$PANEL01_TEST_ROOT/var/lib/nostek/panel-01/state" 2>/dev/null | tail -n1 | cut -d= -f2; }
CORE() { echo "$PANEL01_TEST_ROOT/srv/nostek/core"; }

# --- refusals and preflight (nothing changes)
new_env; FAKE_HOSTNAME=other; run PREFLIGHT "${A[@]}"; ok "wrong host name stops" '[ $RC = 4 ] && grep -q "WRONG HOST" "$T/stderr"'
new_env; export FAKE_LOCAL_IP=10.0.0.5 FAKE_PUBLIC_IP=203.0.113.1; run PREFLIGHT "${A[@]}"; ok "wrong address stops" '[ $RC = 4 ]'
new_env; unset SUDO_USER; run PREFLIGHT "${A[@]}"; ok "root shell refused" '[ $RC = 3 ]'
new_env; run PREFLIGHT --ack PANEL-01 --expect-ip 198.51.100.7 --expect-host fake-vps --domain 'Panel.Example.test;x'; ok "bad domain refused" '[ $RC = 3 ]'
new_env; run APPLY "${A[@]}" --src-commit main; ok "commit must be a full id" '[ $RC = 3 ] && [ ! -d "$(CORE)" ]'
new_env; echo phase=BASE_DONE > "$PANEL01_TEST_ROOT/var/lib/nostek/host-02/state"; run PREFLIGHT "${A[@]}"; ok "needs HOST-02 done" '[ $RC = 1 ] && has "HOST-02 is not DONE"'
new_env; rm -f "$PANEL01_TEST_ROOT/var/lib/nostek/host-02/state"; mkdir -p "$PANEL01_TEST_ROOT/var/lib/nostek/inst-01"; echo phase=BASE_DONE > "$PANEL01_TEST_ROOT/var/lib/nostek/inst-01/state"; run PREFLIGHT "${A[@]}"; ok "the installer's baseline (INST-01) is enough" 'has "PASS baseline by the installer (INST-01)" && ! has "HOST-02 is not DONE"'
new_env; rm -f "$PANEL01_TEST_ROOT/var/lib/nostek/host-02/state"; mkdir -p "$PANEL01_TEST_ROOT/var/lib/nostek/inst-01"; echo phase=INSTALLING > "$PANEL01_TEST_ROOT/var/lib/nostek/inst-01/state"; run PREFLIGHT "${A[@]}"; ok "an unfinished installer baseline is not" '[ $RC = 1 ] && has "HOST-02 is not DONE"'
new_env; FAKE_DNS=203.0.113.9; run PREFLIGHT "${A[@]}"; ok "dns must point to this host" '[ $RC = 1 ] && has "does not point"'
new_env; run PREFLIGHT "${A[@]}"; ok "preflight passes and changes nothing" '[ $RC = 0 ] && has "RESULT PANEL-01 PREFLIGHT PASS" && [ ! -e "$PANEL01_TEST_ROOT/srv" ]'
new_env; run APPLY "${A[@]}" --src-commit 0000000000000000000000000000000000000000; ok "unknown commit stops before any change" '[ $RC = 1 ] && [ ! -d "$(CORE)" ] && [ -z "$(phase)" ]'

# --- full life cycle on the real engine
new_env; run APPLY "${A[@]}" --src-commit "$COMMIT"; ok "apply passes" '[ $RC = 0 ] && has "RESULT PANEL-01 APPLY PASS" && [ "$(phase)" = APPLIED ]'
ok ".env is 600, data dirs owned by panel user" '[ "$(stat -c %a "$(CORE)/.env")" = 600 ] && [ "$(stat -c %u "$PANEL01_TEST_ROOT/srv/nostek/panel")" = 65532 ] && [ "$(stat -c %a "$PANEL01_TEST_ROOT/srv/nostek/edge/acme")" = 700 ] && [ "$(stat -c "%a %u" "$PANEL01_TEST_ROOT/srv/nostek/edge/logs")" = "700 65532" ] && [ "$(stat -c %a "$PANEL01_TEST_ROOT/srv/nostek/edge/waf")" = 755 ] && [ "$(stat -c %a "$PANEL01_TEST_ROOT/srv/nostek/sftp")" = 700 ] && [ "$(stat -c %a "$PANEL01_TEST_ROOT/srv/nostek/sftp-state")" = 700 ]'
ok "source fetched at the exact commit" '[ "$(git -C "$PANEL01_TEST_ROOT/srv/nostek/src/$COMMIT" rev-parse HEAD)" = "$COMMIT" ]'
ok "only edge (80, 443) and sftp (2222) publish" '[ "$(docker ps --filter label=com.docker.compose.project=nostek-core --format "{{.Ports}}" | grep -c "0.0.0.0:")" = 2 ] && docker ps --filter label=com.docker.compose.service=sftp --format "{{.Ports}}" | grep -q "0.0.0.0:2222->2222" && docker ps --filter label=com.docker.compose.service=edge --format "{{.Ports}}" | grep -q "0.0.0.0:443->8443"'
# the edge picks the panel up a few seconds after APPLY returns: try for up to 30 s
# (the page is read whole first: with pipefail, curl | grep -q fails when grep stops reading early and curl gets SIGPIPE)
login_ok() { local page; [ "$(curl -s -o /dev/null -w "%{http_code}" -H "Host: $D" http://127.0.0.1/)" = 301 ] && page="$(curl -sk --resolve "$D:443:127.0.0.1" "https://$D/login")" && grep -q "np_csrf\|name=\"password\"" <<<"$page"; }
ok "http redirects, https serves the login" 'for _ in $(seq 1 15); do login_ok && break; sleep 2; done; login_ok'
# --- UPD-02: while the panel has no route, the update page answers its domain (503); other names never reach it
ok "update page responder healthy, read-only, page installed" '[ "$(docker inspect -f "{{.State.Health.Status}} {{.HostConfig.ReadonlyRootfs}}" nostek-core-maint-1)" = "healthy true" ] && [ "$(stat -c %a "$PANEL01_TEST_ROOT/srv/nostek/edge/maint/index.html")" = 644 ] && [ -f "$(CORE)/maint/nginx.conf" ]'
maint_get() { curl -sk -D "$T/h" -o "$T/b" -H "Accept-Language: id" --resolve "$D:443:127.0.0.1" "https://$D$1"; }
maint_get /settings; ok "panel running: its own answer, not the update page" '! grep -qi "^x-nostek-maint:" "$T/h"'
docker stop nostek-core-panel-1 >/dev/null
for _ in $(seq 1 20); do maint_get /settings/update; grep -qi "^x-nostek-maint: 1" "$T/h" && break; sleep 1; done
ok "panel away: its domain answers 503 with the update page" 'head -n1 "$T/h" | grep -q " 503" && grep -qi "^x-nostek-maint: 1" "$T/h" && grep -qi "^retry-after:" "$T/h" && grep -q "Panel sedang diperbarui" "$T/b"'
printf '{"phase":"RUNNING","from":"v1.0.0","to":"v1.0.1","step":"3/4","started":1,"zone":"Asia/Jakarta"}\n' > "$PANEL01_TEST_ROOT/srv/nostek/edge/maint/status.json"; chmod 644 "$PANEL01_TEST_ROOT/srv/nostek/edge/maint/status.json"
maint_get /.nostek-maint/status.json; ok "the update's status file is served" 'grep -q "\"step\":\"3/4\"" "$T/b"'
OTHER="$(curl -sk -o /dev/null -w "%{http_code}" -D - --resolve "other.example.test:443:127.0.0.1" "https://other.example.test/")"
ok "another name never gets the update page" '! grep -qi "x-nostek-maint" <<<"$OTHER"'
rm -f "$PANEL01_TEST_ROOT/srv/nostek/edge/maint/status.json"
docker start nostek-core-panel-1 >/dev/null
ok "panel back: its own pages again" 'for _ in $(seq 1 30); do login_ok && break; sleep 2; done; login_ok'
run APPLY "${A[@]}" --src-commit "$COMMIT"; ok "second apply refused" '[ $RC = 3 ]'
run SETUP-LINK "${A[@]}"; L1="$(grep -oE "https://$D/setup/[A-Za-z0-9_-]+" <<<"$OUT")"; ok "setup link printed" '[ $RC = 0 ] && [ -n "$L1" ] && has "valid_until="'
run SETUP-LINK "${A[@]}"; ok "new setup link cancels the old one" '[ $RC = 0 ] && [ "$(curl -sk -o /dev/null -w "%{http_code}" --resolve '"$D"':443:127.0.0.1 "$L1")" != 200 ]'
run ADMIN-ROTATE "${A[@]}" --email nobody@example.test; ok "rotate for unknown admin refused" '[ $RC = 3 ]'
run VERIFY "${A[@]}"; ok "verify passes" '[ $RC = 0 ] && has "RESULT PANEL-01 VERIFY PASS" && has "sisa_uji=0" && has "socket proxy refuses writes"'
docker run -d --name np-test-pub -p 127.0.0.1:18080:8080 "nostek/panel:v$(tr -d "[:space:]" < "$REPO/VERSION")" >/dev/null 2>&1
run VERIFY "${A[@]}"; ok "verify fails when another container publishes ports" '[ $RC = 1 ] && has "other than edge and sftp publish"'
docker rm -f np-test-pub >/dev/null 2>&1
echo keep > "$PANEL01_TEST_ROOT/srv/nostek/panel/marker"
run REVERT "${A[@]}"; ok "revert stops stack, moves core aside, keeps data" '[ $RC = 0 ] && [ "$(phase)" = REVERTED ] && [ ! -d "$(CORE)" ] && ls -d "$PANEL01_TEST_ROOT"/var/backups/nostek/panel-01/*-revert/core >/dev/null 2>&1 && [ -f "$PANEL01_TEST_ROOT/srv/nostek/panel/marker" ] && [ -z "$(docker ps -q --filter label=com.docker.compose.project=nostek-core)" ]'
run APPLY "${A[@]}" --src-commit "$COMMIT"; ok "apply again after revert reuses source and image" '[ $RC = 0 ] && has "already present" && has "already built"'

# --- UPDATE: a second commit (release 9.9.9) in a scratch clone of this repository
UPD="$(mktemp -d)"; git clone -q "$REPO" "$UPD/repo"; git -C "$UPD/repo" checkout -q "$COMMIT"
echo 9.9.9 > "$UPD/repo/VERSION"; GIT_AUTHOR_DATE=2026-01-01T00:00:00Z GIT_COMMITTER_DATE=2026-01-01T00:00:00Z git -C "$UPD/repo" -c user.name=t -c user.email=t@example.test commit -qam "test release"  # fixed dates: same id every run
C2="$(git -C "$UPD/repo" rev-parse HEAD)"
new_env; run UPDATE "${A[@]}" --src-commit "$C2"; ok "update refused when nothing is applied" '[ $RC = 3 ]'
export PANEL01_TEST_REPO="file://$UPD/repo"
run APPLY "${A[@]}" --src-commit "$COMMIT"; ok "apply shows the release, not a commit" '[ $RC = 0 ] && has "version=v$(tr -d "[:space:]" < "$REPO/VERSION")" && ! has "image=${COMMIT:0:12}"'
ok "backup result hook installed" 'grep -qx "ExecStopPost=/usr/local/sbin/nostek-backup-status" "$PANEL01_TEST_ROOT/etc/systemd/system/nostek-backup.service.d/50-nostek-panel-status.conf" && grep -q "result=%s unix=%s" "$PANEL01_TEST_ROOT/usr/local/sbin/nostek-backup-status"'
run UPDATE "${A[@]}" --src-commit "$COMMIT"; ok "update to the running commit refused" '[ $RC = 3 ]'
echo keep > "$PANEL01_TEST_ROOT/srv/nostek/panel/marker"
EDGE_ID="$(docker inspect -f "{{.Id}}" nostek-core-edge-1 2>/dev/null)"
run UPDATE "${A[@]}" --src-commit "$C2"; ok "update keeps the edge running (websites stay up)" '[ -n "$EDGE_ID" ] && [ "$(docker inspect -f "{{.Id}}" nostek-core-edge-1)" = "$EDGE_ID" ]'
ok "update swaps to the new release, data kept" '[ $RC = 0 ] && has "RESULT PANEL-01 UPDATE PASS version=v9.9.9" && [ "$(phase)" = APPLIED ] && [ -f "$PANEL01_TEST_ROOT/srv/nostek/panel/marker" ] && [ "$(docker run --rm nostek/panel:v9.9.9 version)" = v9.9.9 ]'
run VERIFY "${A[@]}"; ok "verify after update names the release" '[ $RC = 0 ] && has "version=v9.9.9"'
# --- PIMG-01: a panel image built elsewhere from the same commit, pulled from a registry and run by its digest
REG=127.0.0.1:5000/team
# host network, no published port: PANEL-01 refuses other containers that publish ports
docker run -d --name np-test-registry --network host -e REGISTRY_HTTP_ADDR=127.0.0.1:5000 registry@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373 >/dev/null
for _ in $(seq 1 15); do curl -fs http://127.0.0.1:5000/v2/ >/dev/null && break; sleep 1; done
printf 'FROM nostek/panel:v9.9.9\nLABEL id.nostek.panel.revision=%s\n' "$C2" | docker build -q -t "$REG/panel:v9.9.9" - >/dev/null
printf 'FROM nostek/panel:v9.9.9\nLABEL id.nostek.panel.revision=%s\n' "$COMMIT" | docker build -q -t "$REG/wrong:v9.9.9" - >/dev/null
docker push -q "$REG/panel:v9.9.9" >/dev/null && docker push -q "$REG/wrong:v9.9.9" >/dev/null
envimg() { grep '^PANEL_IMAGE=' "$(CORE)/.env" | cut -d= -f2-; }
run UPDATE "${A[@]}" --src-commit "$C2" --panel-image 'Team/Panel:v1'; ok "bad image repository refused" '[ $RC = 3 ]'
run VERIFY "${A[@]}" --panel-image "$REG/panel"; ok "panel image only with APPLY or UPDATE" '[ $RC = 3 ]'
run UPDATE "${A[@]}" --src-commit "$C2" --panel-image "$REG/wrong"; ok "an image of another commit is refused, the running one stays" '[ $RC = 1 ] && has "not $C2" && [ "$(envimg)" = nostek/panel:v9.9.9 ] && [ "$(phase)" = APPLIED ]'
run UPDATE "${A[@]}" --src-commit "$C2" --panel-image "$REG/nothing"; ok "an image that cannot be pulled is refused" '[ $RC = 1 ] && has "cannot pull" && [ "$(envimg)" = nostek/panel:v9.9.9 ]'
run UPDATE "${A[@]}" --src-commit "$C2" --panel-image "$REG/panel"; ok "the image built elsewhere runs by its digest" '[ $RC = 0 ] && [[ "$(envimg)" == "$REG/panel@sha256:"* ]] && docker inspect -f "{{.Config.Image}}" nostek-core-panel-1 | grep -q "^$REG/panel@sha256:" && grep -qx "panel_image=$REG/panel" "$PANEL01_TEST_ROOT/var/lib/nostek/panel-01/state"'
run UPDATE "${A[@]}" --src-commit "$C2"; ok "the choice is kept: the running commit is not updated again" '[ $RC = 3 ] && [[ "$(envimg)" == "$REG/panel@sha256:"* ]]'
run UPDATE "${A[@]}" --src-commit "$C2" --panel-image none; ok "none goes back to the image built here" '[ $RC = 0 ] && [ "$(envimg)" = nostek/panel:v9.9.9 ] && grep -qx "panel_image=none" "$PANEL01_TEST_ROOT/var/lib/nostek/panel-01/state"'

# --- SITE-03: trusted proxies in front, changed without a new release, kept by later updates
for bad in "0.0.0.0/0" "10.0.0.1;id" "not-an-ip"; do
  run UPDATE "${A[@]}" --src-commit "$C2" --trusted-proxies "$bad"; ok "trusted proxy $bad refused" '[ $RC = 3 ]'
done
run VERIFY "${A[@]}" --trusted-proxies 10.9.0.0/16; ok "trusted proxies only with APPLY or UPDATE" '[ $RC = 3 ]'
run UPDATE "${A[@]}" --src-commit "$C2" --trusted-proxies "10.9.0.0/16, 2001:db8::/32"; ok "trusted proxies set on the running release, edge and firewall take them" '[ $RC = 0 ] && has "RESULT PANEL-01 UPDATE PASS trusted_proxies=10.9.0.0/16,2001:db8::/32" && grep -qx "EDGE_TRUSTED_PROXIES=10.9.0.0/16,2001:db8::/32" "$(CORE)/.env" && docker inspect -f "{{join .Args \" \"}}" nostek-core-edge-1 | grep -q "forwardedHeaders.trustedIPs=10.9.0.0/16,2001:db8::/32" && docker inspect -f "{{range .Config.Env}}{{println .}}{{end}}" nostek-core-waf-1 | grep -qx "EDGE_TRUSTED_PROXIES=10.9.0.0/16,2001:db8::/32"'
run VERIFY "${A[@]}"; ok "verify names the trusted proxies" '[ $RC = 0 ] && has "trusted proxies in front: 10.9.0.0/16,2001:db8::/32"'
run UPDATE "${A[@]}" --src-commit "$C2" --trusted-proxies none; ok "trusted proxies cleared" '[ $RC = 0 ] && ! grep -q EDGE_TRUSTED_PROXIES "$(CORE)/.env" && docker inspect -f "{{join .Args \" \"}}" nostek-core-edge-1 | grep -q "trustedIPs=127.0.0.1/32"'
rm -rf "$UPD"; export PANEL01_TEST_REPO="file://$REPO"

# --- production certificate path: no certificate yet must not block APPLY, but VERIFY must not pass
new_env; export PANEL01_TEST_STRICT_TLS=1; run APPLY "${A[@]}" --src-commit "$COMMIT"; ok "apply passes while certificate is pending" '[ $RC = 0 ] && has "cert=pending" && [ "$(phase)" = APPLIED ]'
run VERIFY "${A[@]}"; ok "verify fails without a valid certificate" '[ $RC = 1 ] && has "certificate for '"$D"' not valid"'
unset PANEL01_TEST_STRICT_TLS

cleanup; docker rmi -f nostek/panel:v9.9.9 >/dev/null 2>&1; TMP_ALL="$(mktemp -d)"
LEFT="$( { docker ps -aq --filter label=com.docker.compose.project=nostek-core; docker ps -aq --filter name=np-test-pub; } | wc -l)"
if [ "$BAD" = 0 ] && [ "$LEFT" = 0 ]; then echo "RESULT PANEL-01 HARNESS PASS tests=$TESTS sisa_uji=0"; exit 0; fi
echo "RESULT PANEL-01 HARNESS FAIL bad=$BAD/$TESTS sisa_uji=$LEFT"; exit 1
