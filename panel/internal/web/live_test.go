package web

import (
	"io/fs"
	"strings"
	"testing"

	webassets "github.com/thuekx/nostek-panel/panel/web"
)

// LIVE-01: the dashboard's live refresh found its part with a bare [data-live], which on a website page matched the
// stack card's "live" badge. Its empty value made the poll fetch the whole page every 15 seconds and put it inside
// the badge: the page showed twice until the stack card was swapped. Each live part now has its own name, and a
// whole page is never put into a part.
func TestLivePartsDoNotCross(t *testing.T) {
	js, err := fs.ReadFile(webassets.FS, "static/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(js)
	if strings.Contains(s, `querySelector("[data-live]")`) {
		t.Error(`app.js still finds a live part with a bare [data-live]`)
	}
	for _, want := range []string{`document.getElementById("dash-live")`, `card.querySelector("[data-stack-live]")`, `/<html[\s>]/i.test(html)`} {
		if !strings.Contains(s, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	e := newEnv(t)
	e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	_, body, _ := e.get(e.c, "/sites/voltix-id")
	if !strings.Contains(body, `data-stack="/stack/voltix-id"`) || !strings.Contains(body, "data-stack-live hidden") {
		t.Fatal("site page lacks the stack card or its live badge")
	}
	if strings.Contains(body, "data-live ") || strings.Contains(body, "data-live>") || strings.Contains(body, `data-live="`) {
		t.Error("site page carries a dashboard live part")
	}
	_, body, _ = e.get(e.c, "/")
	if !strings.Contains(body, `id="dash-live" data-live="/?part=live`) {
		t.Error("dashboard lost its live part")
	}
}
