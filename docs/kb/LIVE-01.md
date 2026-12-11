# KB LIVE-01: website page shown twice inside itself

- **Seen:** 2026-12-10 on a server running v1.72.0 / v1.73.x (website page of a Git app). Introduced in v1.64.0 (DASH-02).
  Fixed in v1.73.3.
- **Symptom:** about 15 seconds after a website page opens, the whole page (menu, tabs, every card) appears a
  second time inside the page, under **Resources**, next to the **Stack** card; a few seconds later the page is
  normal again. Nothing changes on the server.
- **Check:** in the browser's developer tools, Network tab, filter on the website's own address: a request for the
  page itself (`/sites/<id>`, type fetch) every 15 seconds means the old script. In the console,
  `document.querySelectorAll("h1").length` greater than 1 while it shows.
- **Cause:** the Dashboard's live refresh (`dash()` in `panel/web/static/js/app.js`) runs on every page and looked
  for its part with a bare `[data-live]`. On a website page this matched the Stack card's **Live** badge, whose
  attribute had no value, so `fetch("")` loaded the current page and the script put the whole page into the badge.
  The stack poll then counted twice as many containers, swapped the card and the copy went away, until the next
  refresh into the now detached badge (invisible).
- **Fix:** `dash()` uses `#dash-live` only; the Stack badge is `data-stack-live`; a live answer that is a whole page
  (`<html`) counts as a failed refresh. Test `panel/internal/web/live_test.go`.
- **Prevention:** a script that runs on every page finds its element by an id or a name used by that one feature,
  never by a generic attribute another card may use; a part refresh never inserts a whole page (a redirect to
  sign-in or an error page is a failed refresh, shown as not live).
