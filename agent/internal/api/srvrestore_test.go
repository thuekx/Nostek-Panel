package api

import (
	"os"
	"strings"
	"testing"
)

func TestServerRestoreRoutes(t *testing.T) {
	c, logPath := serve(t, map[int]bool{os.Getuid(): true})
	const pass = "server passphrase 42"
	code, out := do(t, c, "GET", "/v1/server-restore?panel_version=v1.72.0", "")
	if code != 200 || out["checked"] != false || out["sites"] != float64(0) {
		t.Fatalf("status %d %v", code, out)
	}
	if code, _, _ := raw(t, c, "PUT", "/v1/server-restore/file?name=x.npbk", "text/plain", "x"); code != 400 {
		t.Fatalf("wrong content type: %d", code)
	}
	if code, _, _ := raw(t, c, "PUT", "/v1/server-restore/file?name=x.npbk&path=/etc", "application/octet-stream", "x"); code != 400 {
		t.Fatalf("unknown parameter: %d", code)
	}
	if code, body, _ := raw(t, c, "PUT", "/v1/server-restore/file?name=x.npbk", "application/octet-stream", "not a sealed file"); code != 400 || !strings.Contains(body, "not a Nostek server backup") {
		t.Fatalf("not a backup: %d %s", code, body)
	}
	if code, out := do(t, c, "POST", "/v1/server-restore/check", `{"passphrase":"`+pass+`"}`); code != 400 || !strings.Contains(out["error"].(string), "no server backup is waiting") {
		t.Fatalf("check without a file: %d %v", code, out)
	}
	if code, _ := do(t, c, "POST", "/v1/server-restore/check", `{"passphrase":"short"}`); code != 400 {
		t.Fatalf("short passphrase: %d", code)
	}
	if code, out := do(t, c, "POST", "/v1/server-restore/start", `{"panel_version":"v1.72.0"}`); code != 400 || !strings.Contains(out["error"].(string), "check the file") {
		t.Fatalf("start without a check: %d %v", code, out)
	}
	if code, _ := do(t, c, "POST", "/v1/server-restore/fetch", `{"dest":"d00000000","name":"nostek-server-20261201-020000.npbk"}`); code != 404 {
		t.Fatalf("unknown destination: %d", code)
	}
	if code, _ := do(t, c, "GET", "/v1/backup-plan/dests/d00000000/backups", ""); code != 404 {
		t.Fatalf("unknown destination list: %d", code)
	}
	if code, _ := do(t, c, "POST", "/v1/server-restore/noted", ""); code != 404 {
		t.Fatalf("noted without a restore: %d", code)
	}
	if code, _ := do(t, c, "POST", "/v1/server-restore/clear", ""); code != 200 {
		t.Fatalf("clear: %d", code)
	}
	log, _ := os.ReadFile(logPath)
	if strings.Contains(string(log), pass) || !strings.Contains(string(log), "server-restore") {
		t.Fatalf("audit log:\n%s", log)
	}
}
