package api

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestImportRoutes(t *testing.T) {
	c, _ := serve(t, map[int]bool{os.Getuid(): true})
	if code, _, _ := raw(t, c, "POST", "/v1/imports", "text/plain", "x"); code != 400 {
		t.Fatalf("content type: %d", code)
	}
	code, body, _ := raw(t, c, "POST", "/v1/imports", "application/octet-stream", "not an archive, only some text")
	if code != 200 {
		t.Fatalf("upload: %d %s", code, body)
	}
	var v struct {
		ID, State, Error string
	}
	_ = json.Unmarshal([]byte(body), &v)
	for i := 0; i < 300 && v.State != "failed"; i++ {
		time.Sleep(10 * time.Millisecond)
		_, out := do(t, c, "GET", "/v1/imports/"+v.ID, "")
		v.State, _ = out["state"].(string)
	}
	if v.State != "failed" {
		t.Fatalf("scan of text: %+v", v)
	}
	for _, p := range []string{"/v1/imports/nope", "/v1/imports/0123456789abcdef"} {
		if code, _ := do(t, c, "GET", p, ""); code != 404 {
			t.Errorf("GET %s: %d", p, code)
		}
	}
	if code, _ := do(t, c, "POST", "/v1/sites/nope/fill", `{"import":"`+v.ID+`","root":"."}`); code != 400 && code != 404 {
		t.Errorf("fill unknown site: %d", code)
	}
	if code, _ := do(t, c, "POST", "/v1/sites/nope/fill", `{"import":"`+v.ID+`","x":1}`); code != 400 {
		t.Errorf("fill odd field: %d", code)
	}
	if code, _ := do(t, c, "POST", "/v1/imports/"+v.ID+"/drop", ""); code != 200 {
		t.Fatalf("drop: %d", code)
	}
	if code, _ := do(t, c, "POST", "/v1/imports/"+v.ID+"/drop", ""); code != 404 {
		t.Fatalf("drop again: %d", code)
	}
}
