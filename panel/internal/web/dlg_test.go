package web

import (
	"io/fs"
	"strings"
	"testing"

	webassets "github.com/thuekx/docker-panel-VPS/panel/web"
)

// DLG-01: every confirmation uses the panel's own dialog; the browser's confirm() box stays only as the fallback
// for browsers without <dialog>, and alert() / prompt() are not used at all.
func TestConfirmDialog(t *testing.T) {
	js, err := fs.ReadFile(webassets.FS, "static/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(js)
	if n := strings.Count(s, "window.confirm("); n != 1 || !strings.Contains(s, `typeof HTMLDialogElement !== "function"`) {
		t.Errorf("window.confirm used %d times, want only the fallback", n)
	}
	for _, bad := range []string{"alert(", "prompt("} {
		if strings.Contains(s, bad) {
			t.Errorf("app.js uses %s", bad)
		}
	}
	// DLG-02: built with the page, opened again as a modal when the browser left it out of the top layer
	for _, want := range []string{"showModal()", `createElement("dialog")`, `"aria-labelledby"`, "prefers-reduced-motion",
		`dlg.matches(":modal")`, `document.querySelector("[data-confirm]")) build();`, `e.key === "Escape"`} {
		if !strings.Contains(s, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	e := newEnv(t)
	e.setupAdmin(e.c, "admin@example.test")
	for _, c := range []struct{ lang, cancel, ok string }{{"en", "Cancel", "Continue"}, {"id", "Batal", "Lanjutkan"}} {
		e.c.PostForm(e.ts.URL+"/lang", map[string][]string{"lang": {c.lang}})
		_, body, _ := e.get(e.c, "/settings/api")
		if !strings.Contains(body, `data-dlgcancel="`+c.cancel+`"`) || !strings.Contains(body, `data-dlgok="`+c.ok+`"`) {
			t.Errorf("%s: layout lacks the dialog labels", c.lang)
		}
	}
}
