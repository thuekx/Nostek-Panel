/* Nostek Panel UI motion: Motion (motion.dev) for entrances, anime.js for the logo and counters.
   Everything is decoration only; the page works without JavaScript and respects reduced motion. */
(function () {
  "use strict";
  var reduce = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  function all(sel) { return Array.prototype.slice.call(document.querySelectorAll(sel)); }

  function bars() {
    all("[data-bar]").forEach(function (el) {
      var v = Math.max(0, Math.min(100, parseInt(el.getAttribute("data-bar"), 10) || 0));
      if (reduce || !window.anime) { el.style.width = v + "%"; return; }
      window.anime.animate(el, { width: ["0%", v + "%"], duration: 1100, delay: 250, ease: "outExpo" });
    });
  }

  function counters() {
    if (reduce || !window.anime) return;
    all("[data-count]").forEach(function (el) {
      var target = parseInt(el.getAttribute("data-count"), 10) || 0;
      var o = { v: 0 };
      window.anime.animate(o, { v: target, duration: 1100, delay: 200, ease: "outExpo",
        onUpdate: function () { el.textContent = Math.round(o.v); } });
    });
  }

  function logo() {
    if (reduce || !window.anime) return;
    var parts = all(".mark .m-part");
    if (!parts.length) return;
    window.anime.animate(parts, {
      opacity: [0, 1],
      translateY: [-8, 0],
      scale: [0.92, 1],
      delay: window.anime.stagger(90),
      duration: 700,
      ease: "outBack(1.6)"
    });
  }

  function entrances() {
    if (reduce || !window.Motion) return;
    var animate = window.Motion.animate, stagger = window.Motion.stagger;
    var cards = all("[data-anim=card]");
    if (cards.length) animate(cards, { opacity: [0, 1], y: [18, 0], filter: ["blur(6px)", "blur(0px)"] }, { duration: 0.55, delay: stagger(0.07), ease: [0.22, 1, 0.36, 1] });
    var nav = all("[data-anim=nav]");
    if (nav.length) animate(nav, { opacity: [0, 1], x: [-12, 0] }, { duration: 0.4, delay: stagger(0.05) });
    var items = all("[data-anim=item]");
    if (items.length) animate(items, { opacity: [0, 1], y: [6, 0] }, { duration: 0.3, delay: stagger(0.025, { startDelay: 0.25 }) });
    var pop = all("[data-anim=pop]");
    if (pop.length) animate(pop, { opacity: [0, 1], scale: [0.9, 1] }, { type: "spring", bounce: 0.35, duration: 0.6 });
    var t = all("[data-anim=title]");
    if (t.length) animate(t, { opacity: [0, 1], y: [8, 0] }, { duration: 0.45 });
    var shake = all("[data-anim=shake]");
    if (shake.length) animate(shake, { x: [0, -8, 8, -5, 5, 0] }, { duration: 0.45 });
  }

  // Copy buttons: the text is copied, the button turns into a check mark with "Copied" for 2 s, and a small
  // inline notice (announced to screen readers) confirms it next to the button. A failed copy says so and selects
  // the text, so it can be copied by hand.
  function copy() {
    var body = document.body;
    var okText = body.getAttribute("data-copied") || "Copied", failText = body.getAttribute("data-copyfail") || "Copy failed";
    function fallback(text) {
      var ta = document.createElement("textarea");
      ta.value = text; ta.setAttribute("readonly", ""); ta.style.position = "fixed"; ta.style.opacity = "0";
      body.appendChild(ta); ta.select();
      var ok = false;
      try { ok = document.execCommand("copy"); } catch (e) { ok = false; }
      body.removeChild(ta);
      return ok ? Promise.resolve() : Promise.reject(new Error("copy"));
    }
    function selectText(el) {
      var r = document.createRange(); r.selectNodeContents(el);
      var sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(r);
    }
    function notice(b, text, good) {
      var n = b.parentNode.querySelector(".copy-note");
      if (!n) {
        n = document.createElement("span");
        n.className = "copy-note"; n.setAttribute("role", "status"); n.setAttribute("aria-live", "polite");
        b.insertAdjacentElement("afterend", n);
      }
      n.textContent = text; n.classList.toggle("bad", !good); n.classList.add("on");
      if (!reduce && window.Motion) window.Motion.animate(n, { opacity: [0, 1], y: [6, 0], scale: [0.92, 1] }, { type: "spring", bounce: 0.4, duration: 0.45 });
      clearTimeout(n._t);
      n._t = setTimeout(function () { n.classList.remove("on"); }, 2200);
    }
    all("[data-copy]").forEach(function (b) {
      var label = b.textContent;
      b.addEventListener("click", function () {
        var el = document.getElementById(b.getAttribute("data-copy"));
        if (!el) return;
        var text = el.textContent;
        var p = navigator.clipboard && window.isSecureContext ? navigator.clipboard.writeText(text).catch(function () { return fallback(text); }) : fallback(text);
        p.then(function () {
          b.classList.add("copied"); b.textContent = "\u2713 " + okText;
          if (!reduce && window.Motion) window.Motion.animate(b, { scale: [1, 0.92, 1.06, 1] }, { duration: 0.4 });
          notice(b, okText, true);
          clearTimeout(b._t);
          b._t = setTimeout(function () { b.classList.remove("copied"); b.textContent = label; }, 2000);
        }, function () {
          selectText(el);
          notice(b, failText, false);
        });
      });
    });
  }

  // A running job page follows its progress without reloading: it polls the job status (JSON),
  // moves the progress bar and the steps, and swaps in the finished card once when the job ends.
  function job() {
    var card = document.querySelector("[data-job]");
    if (!card) return;
    var url = card.getAttribute("data-job"), started = Date.now(), fails = 0, timer = null;
    var bar = card.querySelector(".progress i"), meter = card.querySelector(".progress"), clock = card.querySelector("[data-elapsed]");
    function tick() {
      if (!clock) return;
      var s = Math.floor((Date.now() - started) / 1000);
      clock.textContent = Math.floor(s / 60) + ":" + ("0" + (s % 60)).slice(-2);
    }
    var clockTimer = setInterval(tick, 1000); tick();
    function setBar(p) {
      if (!bar) return;
      bar.removeAttribute("data-pct");
      bar.style.width = Math.max(6, p) + "%";
      if (meter) meter.setAttribute("aria-valuenow", String(p));
    }
    function setSteps(steps) {
      var rows = card.querySelectorAll("[data-step]");
      if (steps.length && rows.length !== steps.length) { location.reload(); return; } // the list of steps changed
      steps.forEach(function (st) {
        var li = card.querySelector('[data-step="' + (window.CSS && CSS.escape ? CSS.escape(st.key) : st.key) + '"]');
        if (!li) { location.reload(); return; }
        if (li.classList.contains("st-" + st.state)) return;
        li.className = "st-" + st.state;
        if (!reduce && window.Motion && (st.state === "done" || st.state === "active" || st.state === "failed")) {
          window.Motion.animate(li.querySelector(".dot"), { scale: [0.6, 1.15, 1] }, { duration: 0.5, ease: [0.34, 1.56, 0.64, 1] });
          window.Motion.animate(li.querySelector(".txt"), { opacity: [0.3, 1], x: [-6, 0] }, { duration: 0.35 });
        }
      });
    }
    function finish() {
      clearInterval(clockTimer);
      if (card.hasAttribute("data-job-reload")) { location.reload(); return; } // the page lists what the job made
      fetch(location.href, { credentials: "same-origin", cache: "no-store" }).then(function (r) { return r.text(); }).then(function (html) {
        var next = new DOMParser().parseFromString(html, "text/html").getElementById("job");
        if (!next) { location.reload(); return; }
        card.replaceWith(next);
        copy();
        if (!reduce && window.Motion) {
          var parts = next.querySelectorAll(".job-done, [data-anim=pop]");
          if (parts.length) window.Motion.animate(parts, { opacity: [0, 1], y: [12, 0], scale: [0.97, 1] }, { duration: 0.5, delay: window.Motion.stagger(0.12), ease: [0.22, 1, 0.36, 1] });
        }
      }).catch(function () { location.reload(); });
    }
    // BAK-04: a server restore restarts the panel with the backup's accounts, so this browser's sign-in ends. While
    // the panel is away the card says so and keeps asking; once the panel sends to sign in, the sign-in page opens
    // with a note to use the old server's admin account.
    var restore = card.getAttribute("data-restore"), note = card.querySelector("[data-restore-note]");
    function poll() {
      fetch(url, { credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } })
        .then(function (r) {
          if (restore && r.redirected && r.url.indexOf("/login") >= 0) { location.href = restore; return null; }
          if (!r.ok || r.headers.get("X-Nostek-Maint") || (restore && (r.headers.get("Content-Type") || "").indexOf("application/json") < 0)) throw new Error(String(r.status));
          return r.json();
        })
        .then(function (d) {
          if (!d) return;
          if (restore && d.state === "done") { location.href = restore; return; }
          fails = 0;
          if (d.state === "running") setSteps(d.steps || []); // a finished job swaps in its own card
          var pr = card.querySelector("[data-progress]");
          if (pr) pr.textContent = d.progress || "";
          setBar(d.percent || 0);
          if (d.state === "running") { timer = setTimeout(poll, 1500); return; }
          setBar(d.state === "done" ? 100 : (d.percent || 0));
          setTimeout(finish, d.state === "done" ? 700 : 300);
        })
        .catch(function () {
          fails++;
          if (restore) { // the panel restarts: keep asking, never reload into a sign-in page without the note
            if (note) note.textContent = card.getAttribute("data-restarting");
            timer = setTimeout(poll, 3000);
            return;
          }
          if (fails > 5) { setTimeout(function () { location.reload(); }, 5000); return; }
          timer = setTimeout(poll, 1500 * fails);
        });
    }
    timer = setTimeout(poll, 800);
  }

  // A site page follows its containers: CPU, memory, uptime and restarts update every 5 seconds while the
  // page is visible. When a container changes state the stack card is swapped in once from the page.
  function stack() {
    var card = document.querySelector("[data-stack]");
    if (!card) return;
    var url = card.getAttribute("data-stack"), live = card.querySelector("[data-stack-live]"), fails = 0;
    function set(el, f, v) {
      var x = el.querySelector('[data-f="' + f + '"]');
      if (!x) return;
      if (f.slice(-4) === "_pct" && x.tagName.toLowerCase() === "circle") { // DASH-02: the ring of a container
        var to = Math.max(0, Math.min(100, v)), from = parseFloat(x.getAttribute("stroke-dasharray")) || 0, o = { v: from };
        if (reduce || !window.anime) { x.setAttribute("stroke-dasharray", to + " 100"); return; }
        window.anime.animate(o, { v: to, duration: 700, ease: "outExpo", onUpdate: function () { x.setAttribute("stroke-dasharray", o.v.toFixed(2) + " 100"); } });
        return;
      }
      if (f.slice(-4) === "_pct") {
        var w = Math.max(0, Math.min(100, v)) + "%";
        if (reduce || !window.anime) x.style.width = w; else window.anime.animate(x, { width: w, duration: 700, ease: "outExpo" });
        return;
      }
      if (x.textContent !== String(v)) {
        x.textContent = v;
        if (!reduce && window.Motion) window.Motion.animate(x, { opacity: [0.35, 1] }, { duration: 0.4 });
      }
    }
    function swap() {
      fetch(location.href, { credentials: "same-origin", cache: "no-store" }).then(function (r) { return r.text(); }).then(function (html) {
        var next = new DOMParser().parseFromString(html, "text/html").getElementById("stack");
        if (!next) return;
        card.replaceWith(next); card = next; live = card.querySelector("[data-stack-live]");
        all("#stack [data-bar]").forEach(function (el) { el.style.width = (parseInt(el.getAttribute("data-bar"), 10) || 0) + "%"; });
        if (live) live.hidden = false;
      });
    }
    function poll() {
      if (document.hidden) { setTimeout(poll, 5000); return; }
      fetch(url, { credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } })
        .then(function (r) { if (!r.ok) throw new Error(String(r.status)); return r.json(); })
        .then(function (d) {
          fails = 0;
          if (live) live.hidden = false;
          card.classList.remove("stale");
          var changed = false, seen = 0;
          (d.containers || []).forEach(function (c) {
            var el = card.querySelector('[data-ctr="' + c.service + '"]');
            if (!el) { changed = true; return; }
            seen++;
            if (el.getAttribute("data-state") !== c.state + "/" + c.health) { changed = true; return; }
            set(el, "cpu", c.cpu); set(el, "mem", c.mem); set(el, "since", c.since); set(el, "restarts", c.restarts);
            set(el, "cpu_pct", c.cpu_pct); set(el, "mem_pct", c.mem_pct);
          });
          if (changed || seen !== card.querySelectorAll("[data-ctr]").length) swap();
        })
        .catch(function () { fails++; if (live) live.hidden = true; if (fails > 1) card.classList.add("stale"); })
        .then(function () { setTimeout(poll, fails > 3 ? 20000 : 5000); });
    }
    setTimeout(poll, 3000);
  }

  // DLG-01: asks before an important button with the panel's own dialog instead of the browser's confirm() box.
  // Any submit button with data-confirm (or inside a form with data-confirm) asks first; the dialog's title is the
  // button's own label, the text is the question, a red button marks something that removes or turns off.
  // Esc, Cancel or a click outside closes it; Tab stays inside (native <dialog>); the action still works without
  // JavaScript (deletes go to a 7-day trash). Browsers without <dialog> keep the plain confirm().
  function confirms() {
    var dlg = null, parts = null, pending = null, closing = false;
    var ICO_WARN = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3 2.5 20h19L12 3z"/><path d="M12 10v4.5M12 17.5h.01"/></svg>';
    var ICO_ASK = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9.5"/><path d="M9.6 9.3a2.5 2.5 0 1 1 3.4 2.3c-.6.3-1 .8-1 1.5v.6M12 17h.01"/></svg>';
    function build() {
      var body = document.body;
      dlg = document.createElement("dialog");
      dlg.className = "dlg";
      dlg.setAttribute("aria-labelledby", "dlg-t");
      dlg.setAttribute("aria-describedby", "dlg-m");
      dlg.innerHTML = '<div class="dlg-card"><div class="dlg-ic"></div><div class="dlg-txt"><h2 id="dlg-t"></h2><p id="dlg-m"></p></div>' +
        '<div class="dlg-act"><button type="button" class="ghost dlg-no"></button><button type="button" class="dlg-ok"></button></div></div>';
      body.appendChild(dlg);
      parts = { card: dlg.querySelector(".dlg-card"), ic: dlg.querySelector(".dlg-ic"), t: dlg.querySelector("#dlg-t"),
        m: dlg.querySelector("#dlg-m"), no: dlg.querySelector(".dlg-no"), ok: dlg.querySelector(".dlg-ok") };
      parts.no.textContent = body.getAttribute("data-dlgcancel") || "Cancel";
      parts.no.addEventListener("click", function () { hide(false); });
      parts.ok.addEventListener("click", function () { hide(true); });
      dlg.addEventListener("cancel", function (e) { e.preventDefault(); hide(false); });
      dlg.addEventListener("click", function (e) { if (e.target === dlg) hide(false); });
      // DLG-02: Esc and Tab also work when a browser left the dialog out of the modal top layer
      dlg.addEventListener("keydown", function (e) {
        if (e.key === "Escape") { e.preventDefault(); hide(false); return; }
        if (e.key !== "Tab") return;
        var first = parts.no, last = parts.ok;
        if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
        else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
      });
    }
    function modal() {
      // DLG-02: open as a modal; if the browser still shows it outside the top layer (Firefox did on the first
      // click), close and open it once more. The CSS centres and dims it either way.
      if (dlg.open) dlg.close();
      try { dlg.showModal(); } catch (err) { dlg.setAttribute("open", ""); }
      var isModal = true;
      try { isModal = dlg.matches(":modal"); } catch (err) { /* old browsers: no :modal selector */ }
      if (!isModal) { dlg.close(); try { dlg.showModal(); } catch (err) { dlg.setAttribute("open", ""); } }
    }
    function label(b) {
      var x = (b.textContent || b.value || "").replace(/\s+/g, " ").trim();
      return x || document.body.getAttribute("data-dlgok") || "OK";
    }
    function show(b, text) {
      if (!dlg) build();
      var danger = /(^|\s)danger(-text)?(\s|$)/.test(b.className);
      pending = b; closing = false;
      dlg.classList.toggle("dlg-danger", danger);
      parts.ic.innerHTML = danger ? ICO_WARN : ICO_ASK;
      parts.t.textContent = label(b);
      parts.m.textContent = text;
      parts.ok.textContent = label(b);
      parts.ok.className = "dlg-ok " + (danger ? "danger-solid" : "primary");
      modal();
      // a red action starts on Cancel, so a quick Enter never deletes; other actions start on the action itself
      (danger ? parts.no : parts.ok).focus();
      if (reduce || !window.Motion) return;
      var a = window.Motion.animate;
      a(dlg, { opacity: [0, 1] }, { duration: 0.2 });
      a(parts.card, { opacity: [0, 1], y: [24, 0], scale: [0.94, 1] }, { type: "spring", bounce: 0.32, duration: 0.5 });
      a(parts.ic, { scale: [0.4, 1.12, 1], rotate: danger ? [0, -10, 8, -4, 0] : [-30, 0] }, { duration: 0.6, delay: 0.08 });
      a([parts.t, parts.m, parts.no, parts.ok], { opacity: [0, 1], y: [8, 0] }, { duration: 0.3, delay: window.Motion.stagger(0.05, { startDelay: 0.1 }) });
    }
    function hide(ok) {
      if (!dlg || closing) return;
      closing = true;
      var b = pending; pending = null;
      function done() {
        dlg.close();
        closing = false;
        if (ok && b) { b.setAttribute("data-confirmed", "1"); b.click(); }
        else if (b && b.focus) b.focus();
      }
      if (reduce || !window.Motion) { done(); return; }
      window.Motion.animate(parts.card, { opacity: 0, y: 12, scale: 0.96 }, { duration: 0.16, ease: "easeIn" });
      window.Motion.animate(dlg, { opacity: 0 }, { duration: 0.18 }).then(done, done);
    }
    // DLG-02: build the dialog with the page, so the first click opens a dialog that is already in place
    if (typeof HTMLDialogElement === "function" && document.querySelector("[data-confirm]")) build();
    document.addEventListener("click", function (e) {
      var b = e.target.closest && e.target.closest("button, input[type=submit], input[type=image]");
      if (!b || b.disabled || (b.type !== "submit" && b.type !== "image") || !b.form) return;
      var text = b.getAttribute("data-confirm") || b.form.getAttribute("data-confirm");
      if (!text) return;
      if (b.getAttribute("data-confirmed")) { b.removeAttribute("data-confirmed"); return; }
      e.preventDefault();
      if (typeof HTMLDialogElement !== "function") {
        if (window.confirm(text)) { b.setAttribute("data-confirmed", "1"); b.click(); }
        return;
      }
      show(b, text);
    });
  }

  // upload forms show real progress; the server's redirect decides the next page
  function uploads() {
    all("form[data-upload]").forEach(function (f) {
      f.addEventListener("submit", function (e) {
        if (!window.FormData || !window.XMLHttpRequest) return;
        e.preventDefault();
        var bar = f.querySelector("[data-upload-bar]"), fill = bar && bar.querySelector("i");
        var btn = f.querySelector("button[type=submit]");
        if (bar) bar.hidden = false;
        if (btn) btn.disabled = true;
        var x = new XMLHttpRequest();
        x.open("POST", f.action);
        x.upload.onprogress = function (ev) {
          if (fill && ev.lengthComputable) fill.style.width = Math.round(ev.loaded * 100 / ev.total) + "%";
        };
        x.onload = function () { window.location.assign(x.responseURL || window.location.href); };
        x.onerror = function () { if (btn) btn.disabled = false; if (bar) bar.classList.add("failed"); };
        x.send(new FormData(f));
      });
    });
  }

  // the file editor: Tab inserts a tab, Ctrl/Cmd+S saves, leaving with unsaved changes asks first
  function editor() {
    var f = document.querySelector("form[data-editor]");
    if (!f) return;
    var ta = f.querySelector("textarea"), flag = f.querySelector("[data-dirty]"), dirty = false;
    var mark = function () { dirty = true; if (flag) flag.hidden = false; };
    var save = function () { dirty = false; f.requestSubmit ? f.requestSubmit() : f.submit(); };
    // EDITOR-1: CodeMirror 6 (vendor/codemirror.js, loaded deferred by this page); the textarea stays the form field
    // and the fallback when the bundle is missing
    if (window.NostekEditor) {
      try {
        var ed = window.NostekEditor.mount(ta, {name: ta.getAttribute("data-name"), nonce: ta.getAttribute("data-nonce"), onChange: mark, onSave: save});
        var bar = f.querySelector("[data-editor-bar]"), card = f.closest(".card");
        if (bar) {
          bar.hidden = false;
          var l = bar.querySelector("[data-ed-lang]"); if (l) l.textContent = ed.lang;
          bar.addEventListener("click", function (e) {
            var b = e.target.closest("button[data-ed]"); if (!b) return;
            var what = b.getAttribute("data-ed");
            if (what === "search") ed.search();
            if (what === "wrap") b.setAttribute("aria-pressed", String(ed.toggleWrap()));
            if (what === "full" && card) {
              // the browser's own full screen (Esc leaves it); the card fills it
              if (document.fullscreenElement) document.exitFullscreen();
              else if (card.requestFullscreen) card.requestFullscreen().catch(function () {});
            }
            ed.focus();
          });
          document.addEventListener("fullscreenchange", function () {
            var on = document.fullscreenElement === card, fb = bar.querySelector('[data-ed="full"]');
            card.classList.toggle("ed-full", on); if (fb) fb.setAttribute("aria-pressed", String(on));
          });
          var fbtn = bar.querySelector('[data-ed="full"]');
          if (fbtn && !(card && card.requestFullscreen)) fbtn.hidden = true;
        }
        if (window.matchMedia) window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", function () { ed.syncTheme(); });
        f.addEventListener("submit", function () { dirty = false; });
        window.addEventListener("beforeunload", function (e) { if (dirty) { e.preventDefault(); e.returnValue = ""; } });
        return;
      } catch (err) { ta.hidden = false; }
    }
    ta.addEventListener("input", mark);
    ta.addEventListener("keydown", function (e) {
      if (e.key === "Tab" && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault();
        var a = ta.selectionStart, b = ta.selectionEnd;
        ta.value = ta.value.slice(0, a) + "\t" + ta.value.slice(b);
        ta.selectionStart = ta.selectionEnd = a + 1;
        dirty = true; if (flag) flag.hidden = false;
      }
      if ((e.ctrlKey || e.metaKey) && e.key === "s") { e.preventDefault(); dirty = false; f.requestSubmit ? f.requestSubmit() : f.submit(); }
    });
    f.addEventListener("submit", function () { dirty = false; });
    window.addEventListener("beforeunload", function (e) { if (dirty) { e.preventDefault(); e.returnValue = ""; } });
  }

  // one open ⋯ menu at a time
  function menus() {
    document.addEventListener("click", function (e) {
      all("details.menu[open]").forEach(function (d) { if (!d.contains(e.target)) d.open = false; });
    });
  }

  // long actions (WordPress Tools, start/stop/restart): the button spins and says what runs, every button of the
  // form waits, and a note under it says how long it may take; the page that answers shows the result
  function busy() {
    document.addEventListener("submit", function (e) {
      var f = e.target, b = e.submitter || (f.querySelector && f.querySelector("button[data-busy]"));
      if (!b || !b.hasAttribute("data-busy") || e.defaultPrevented) return;
      setTimeout(function () {
        f.querySelectorAll("button").forEach(function (x) { x.disabled = true; });
        b.classList.add("busy"); b.textContent = b.getAttribute("data-busy");
        var note = f.querySelector(".busy-note") || (f.parentNode && f.parentNode.querySelector(".busy-note"));
        if (note) note.hidden = false;
      }, 0);
    });
  }

  // the one-click login page opens wp-admin by itself (a link the browser follows, so form-action stays 'self')
  function go() {
    var a = document.querySelector("a[data-go]");
    if (a) setTimeout(function () { window.location.replace(a.href); }, 300);
  }

  // the result of a save, delete or other action also shows as a small note at the bottom right for a few seconds,
  // so it is seen without scrolling back up; the banner at the top stays (and is the one screen readers announce)
  function toasts() {
    var box = document.getElementById("toasts");
    if (!box) return;
    var close = document.body.getAttribute("data-toastclose") || "Close";
    all("[data-toast]").slice(0, 3).forEach(function (src) {
      var text = (src.textContent || "").replace(/\s+/g, " ").trim();
      if (!text) return;
      var kind = src.classList.contains("err") ? "err" : src.classList.contains("warn") ? "warn" : "ok";
      var t = document.createElement("div");
      t.className = "toast toast-" + kind;
      var ic = document.createElement("span"); ic.className = "toast-ic"; ic.setAttribute("aria-hidden", "true");
      ic.textContent = kind === "ok" ? "\u2705" : "\u26A0\uFE0F";
      var msg = document.createElement("span"); msg.className = "toast-msg"; msg.textContent = text;
      var x = document.createElement("button"); x.type = "button"; x.className = "toast-x";
      x.setAttribute("aria-label", close); x.title = close; x.textContent = "\u00D7";
      t.appendChild(ic); t.appendChild(msg); t.appendChild(x);
      box.appendChild(t);
      var timer = null, gone = false;
      function hide() {
        if (gone) return; gone = true; clearTimeout(timer);
        if (reduce) { t.remove(); return; }
        t.classList.add("toast-out");
        setTimeout(function () { t.remove(); }, 260);
      }
      function arm() { clearTimeout(timer); timer = setTimeout(hide, kind === "ok" ? 5000 : 9000); }
      x.addEventListener("click", hide);
      t.addEventListener("mouseenter", function () { clearTimeout(timer); });
      t.addEventListener("mouseleave", arm);
      t.addEventListener("focusin", function () { clearTimeout(timer); });
      t.addEventListener("focusout", arm);
      if (!reduce) requestAnimationFrame(function () { t.classList.add("toast-in"); }); else t.classList.add("toast-in");
      arm();
    });
  }


  // passkeys (AUTH-02): add one on the profile page, sign in with one on the login page
  function passkeys() {
    var ok = !!(window.PublicKeyCredential && navigator.credentials);
    all("[data-passkey-none]").forEach(function (x) { x.hidden = ok; });
    if (!ok) return;
    function b64(buf) {
      var s = "", b = new Uint8Array(buf);
      for (var i = 0; i < b.length; i++) s += String.fromCharCode(b[i]);
      return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
    }
    function unb64(s) {
      s = s.replace(/-/g, "+").replace(/_/g, "/"); while (s.length % 4) s += "=";
      var r = atob(s), b = new Uint8Array(r.length);
      for (var i = 0; i < r.length; i++) b[i] = r.charCodeAt(i);
      return b.buffer;
    }
    function post(url, fields) {
      var body = new URLSearchParams();
      Object.keys(fields).forEach(function (k) { body.append(k, fields[k]); });
      return fetch(url, { method: "POST", body: body, credentials: "same-origin", headers: { "Accept": "application/json" } })
        .then(function (r) { return r.json().then(function (j) { if (!r.ok) throw new Error(j.error || r.status); return j; }); });
    }
    function show(box, msg) { var m = box.querySelector("[data-pk-msg]"); if (m) { m.textContent = msg; m.hidden = !msg; } }
    function done(btn, label) { btn.disabled = false; btn.classList.remove("busy"); btn.textContent = label; }
    all("[data-passkey-add]").forEach(function (f) {
      f.hidden = false;
      var btn = f.querySelector("button"), label = btn.textContent;
      f.addEventListener("submit", function (e) {
        e.preventDefault(); show(f, "");
        btn.disabled = true; btn.classList.add("busy"); btn.textContent = btn.getAttribute("data-busy");
        var csrf = f.getAttribute("data-csrf");
        post("/profile/passkeys/begin", { csrf: csrf, password: f.elements.password.value }).then(function (o) {
          o.challenge = unb64(o.challenge); o.user.id = unb64(o.user.id);
          o.excludeCredentials.forEach(function (c) { c.id = unb64(c.id); });
          return navigator.credentials.create({ publicKey: o });
        }).then(function (c) {
          return post("/profile/passkeys/finish", { csrf: csrf, name: f.elements.name.value,
            client: b64(c.response.clientDataJSON), att: b64(c.response.attestationObject) });
        }).then(function (j) { window.location.assign(j.go); })
          .catch(function (err) { done(btn, label); show(f, err && err.name === "NotAllowedError" ? "" : String(err.message || err)); });
      });
    });
    all("[data-passkey-login]").forEach(function (box) {
      box.hidden = false;
      var btn = box.querySelector("button"), label = btn.textContent, csrf = box.getAttribute("data-csrf");
      btn.addEventListener("click", function () {
        show(box, ""); btn.disabled = true; btn.classList.add("busy"); btn.textContent = btn.getAttribute("data-busy");
        post("/login/passkey/begin", { csrf: csrf }).then(function (o) {
          o.challenge = unb64(o.challenge);
          return navigator.credentials.get({ publicKey: o });
        }).then(function (c) {
          var r = c.response;
          return post("/login/passkey/finish", { csrf: csrf, id: b64(c.rawId), client: b64(r.clientDataJSON),
            auth: b64(r.authenticatorData), sig: b64(r.signature), user: r.userHandle ? b64(r.userHandle) : "" });
        }).then(function (j) { window.location.assign(j.go); })
          .catch(function (err) { done(btn, label); show(box, err && err.name === "NotAllowedError" ? "" : String(err.message || err)); });
      });
    });
  }

  // UPD-01: a checkbox with data-reveal shows its fields (and makes them required) only while it is ticked.
  function reveal() {
    all("[data-reveal]").forEach(function (box) {
      var part = document.querySelector(box.getAttribute("data-reveal"));
      if (!part) return;
      function set() {
        part.hidden = !box.checked;
        part.querySelectorAll("input").forEach(function (i) { i.required = box.checked; });
      }
      box.addEventListener("change", set); set();
    });
  }

  // DASH-02: the SVG charts are drawn by the server; here they only grow in (gauges fill, donut parts sweep, lines
  // draw), parts marked data-load are fetched after the page, and the part marked data-live is fetched again every
  // few seconds while the page is visible. A failed refresh keeps the last data and says so on its time stamp.
  // DASH-03: a chart is drawn in its own units and scaled to its card, so its text would grow with a wide card
  // and shrink on a phone. --k (chart units per screen pixel) keeps the axis numbers at one size on screen.
  function chartScale(root) {
    Array.prototype.slice.call((root || document).querySelectorAll("svg.ch-line")).forEach(function (svg) {
      var vb = svg.viewBox && svg.viewBox.baseVal, w = svg.getBoundingClientRect().width;
      if (vb && vb.width && w > 0) svg.style.setProperty("--k", (vb.width / w).toFixed(3));
    });
  }
  var chartResize = null;
  window.addEventListener("resize", function () { clearTimeout(chartResize); chartResize = setTimeout(function () { chartScale(document); }, 120); });
  function chartsIn(root, animate) {
    chartScale(root);
    var go = animate && !reduce && window.anime;
    Array.prototype.slice.call(root.querySelectorAll("[data-bar]")).forEach(function (el) {
      if (!go) el.style.width = Math.max(0, Math.min(100, parseInt(el.getAttribute("data-bar"), 10) || 0)) + "%";
    });
    if (!go) return;
    Array.prototype.slice.call(root.querySelectorAll("[data-gauge],[data-seg]")).forEach(function (el, i) {
      var v = parseFloat(el.getAttribute("data-gauge") || el.getAttribute("data-seg")) || 0, o = { v: 0 };
      el.setAttribute("stroke-dasharray", "0 100");
      window.anime.animate(o, { v: v, duration: 1200, delay: 200 + i * 60, ease: "outExpo",
        onUpdate: function () { el.setAttribute("stroke-dasharray", o.v.toFixed(2) + " 100"); } });
    });
    Array.prototype.slice.call(root.querySelectorAll("[data-line]")).forEach(function (el) {
      var o = { v: 100 };
      el.setAttribute("stroke-dasharray", "100 100");
      el.setAttribute("stroke-dashoffset", "100");
      window.anime.animate(o, { v: 0, duration: 1400, delay: 250, ease: "outQuart",
        onUpdate: function () { el.setAttribute("stroke-dashoffset", o.v.toFixed(2)); },
        onComplete: function () { el.removeAttribute("stroke-dasharray"); el.removeAttribute("stroke-dashoffset"); } });
    });
  }
  function dash() {
    all("[data-load]").forEach(function (box) {
      fetch(box.getAttribute("data-load"), { credentials: "same-origin", cache: "no-store" })
        .then(function (r) { if (!r.ok) throw new Error(String(r.status)); return r.text(); })
        .then(function (html) { box.innerHTML = html; chartsIn(box, true); })
        .catch(function () { box.removeAttribute("data-load"); });
    });
    // LIVE-01: only the dashboard's own live part, by id. A bare [data-live] also matched the "live" badge of a
    // website's stack card, whose empty value made the poll fetch the whole page and put it inside the badge.
    var live = document.getElementById("dash-live");
    if (!live || !live.getAttribute("data-live")) { chartsIn(document, true); return; }
    chartsIn(document, true);
    var every = (parseInt(live.getAttribute("data-every"), 10) || 15) * 1000, fails = 0;
    function poll() {
      if (document.hidden) { setTimeout(poll, every); return; }
      fetch(live.getAttribute("data-live"), { credentials: "same-origin", cache: "no-store" })
        .then(function (r) { if (!r.ok || r.redirected) throw new Error(String(r.status)); return r.text(); })
        .then(function (html) {
          if (/<html[\s>]/i.test(html)) throw new Error("page"); // a whole page (sign-in, error) never goes in a part
          fails = 0; live.innerHTML = html; chartsIn(live, false);
        })
        .catch(function () {
          fails++;
          var at = live.querySelector("[data-live-at]");
          if (at && !at.classList.contains("stale")) { at.classList.add("stale"); at.textContent += " · " + at.getAttribute("data-stale-text"); }
        })
        .then(function () { setTimeout(poll, fails > 3 ? every * 4 : every); });
    }
    setTimeout(poll, every);
  }

  // UPD-01: the update card polls the run's status. While the panel restarts the answer fails for a while; the
  // card says so and keeps asking, then reloads once the run has ended.
  function updater() {
    var card = document.querySelector("[data-update]");
    if (!card || !card.getAttribute("data-busy-run")) return;
    var url = card.getAttribute("data-update"), lines = card.querySelector("[data-upd-lines]"), note = card.querySelector("[data-upd-note]");
    var fails = 0, since = 0;
    // UPD-02: an answer that is not this page's JSON (the panel came back and sends to sign in, or the edge's
    // update page) also means the run moved on: after the panel is back the page is opened again; a long silence
    // offers a reload button instead of spinning forever
    function poll() {
      fetch(url, { credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } })
        .then(function (r) {
          if (r.redirected || r.url.indexOf(url) < 0) { location.reload(); return null; }
          if (r.headers.get("X-Nostek-Maint")) throw new Error("update page");
          if (!r.ok || (r.headers.get("Content-Type") || "").indexOf("application/json") < 0) throw new Error(String(r.status));
          return r.json();
        })
        .then(function (d) {
          if (!d) return;
          fails = 0; since = 0;
          if (note) note.textContent = "";
          if (lines && d.lines) { lines.textContent = d.lines.join("\n") + "\n"; lines.scrollTop = lines.scrollHeight; }
          if (!d.busy) { location.reload(); return; }
          setTimeout(poll, 3000);
        })
        .catch(function () {
          fails++;
          if (!since) since = Date.now();
          if (note) {
            note.textContent = card.getAttribute("data-restarting");
            if (Date.now() - since > 90000 && !note.querySelector("button")) {
              var b = document.createElement("button");
              b.type = "button"; b.className = "ghost btn small"; b.textContent = card.getAttribute("data-reload") || "Reload";
              b.addEventListener("click", function () { location.reload(); });
              note.appendChild(document.createTextNode(" ")); note.appendChild(b);
            }
          }
          setTimeout(poll, Math.min(10000, 3000 + fails * 1000));
        });
    }
    setTimeout(poll, 2000);
  }

  // ENV-02: "Change value" on a row of Environment values opens a small form under that name (only the new value,
  // the name stays), Cancel closes it again. One row is open at a time. Without JavaScript the link goes to the
  // "Add a value" form, where saving an existing name also replaces its value.
  function envEdit() {
    function close(f) {
      f.hidden = true;
      var a = document.querySelector('[data-env-edit][aria-controls="' + f.id + '"]');
      if (a) a.setAttribute("aria-expanded", "false");
      var v = f.querySelector('input[name="value"]'); if (v) { v.value = ""; v.type = "password"; }
    }
    document.addEventListener("click", function (e) {
      var a = e.target.closest && e.target.closest("[data-env-edit]");
      if (a) {
        var f = document.getElementById(a.getAttribute("aria-controls"));
        if (!f) return;
        e.preventDefault();
        var wasOpen = !f.hidden;
        all("form.env-edit").forEach(function (o) { if (!o.hidden) close(o); });
        if (wasOpen) { a.focus(); return; }
        f.hidden = false; a.setAttribute("aria-expanded", "true");
        var v = f.querySelector('input[name="value"]'); if (v) v.focus();
        return;
      }
      var c = e.target.closest && e.target.closest("[data-env-cancel]");
      if (c && c.form) {
        var f2 = c.form; close(f2);
        var a2 = document.querySelector('[data-env-edit][aria-controls="' + f2.id + '"]'); if (a2) a2.focus();
      }
    });
    document.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || !e.target.closest) return;
      var f = e.target.closest("form.env-edit");
      if (f && !f.hidden) { var c = f.querySelector("[data-env-cancel]"); if (c) c.click(); }
    });
  }

  // SHOW-PW-1: every password or secret field (licence keys, tokens) gets an eye button to show what was typed and
  // hide it again, so a typo is seen before saving. Fields marked data-no-eye are left alone. The field goes back to
  // hidden when its form is sent, so the browser never keeps it as plain text.
  function eyes() {
    var body = document.body, show = body.getAttribute("data-pwshow") || "Show", hide = body.getAttribute("data-pwhide") || "Hide";
    var open = '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/></svg>';
    var shut = '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 3l18 18"/><path d="M10.6 5.1A9.9 9.9 0 0 1 12 5c6.4 0 10 7 10 7a17.6 17.6 0 0 1-3.2 4.2"/><path d="M6.6 6.6C3.9 8.3 2 12 2 12s3.6 7 10 7a9.7 9.7 0 0 0 5.4-1.6"/><path d="M9.9 9.9a3 3 0 0 0 4.2 4.2"/></svg>';
    all('input[type="password"]:not([data-no-eye])').forEach(function (inp) {
      if (inp.parentNode && inp.parentNode.classList && inp.parentNode.classList.contains("pw-wrap")) return;
      var wrap = document.createElement("span"); wrap.className = "pw-wrap";
      inp.parentNode.insertBefore(wrap, inp); wrap.appendChild(inp);
      var b = document.createElement("button");
      b.type = "button"; b.className = "pw-eye";
      function set(visible) {
        inp.type = visible ? "text" : "password";
        b.innerHTML = visible ? shut : open;
        b.setAttribute("aria-label", visible ? hide : show); b.title = visible ? hide : show;
        b.setAttribute("aria-pressed", visible ? "true" : "false");
      }
      b.addEventListener("click", function () { var pos = inp.selectionStart; set(inp.type === "password"); inp.focus(); try { inp.setSelectionRange(pos, pos); } catch (e) {} });
      if (inp.form) inp.form.addEventListener("submit", function () { set(false); });
      set(false);
      wrap.appendChild(b);
    });
  }

  // PAGE-01: a long list (table rows, list items, or children marked data-pager-item) inside an element with
  // data-pager="<rows per page>" gets a search box and pages once it holds more rows than one page. Without
  // JavaScript every row stays visible. Rows marked data-pager-fixed (like "up one folder") always stay. The page,
  // the search and the page size are kept per list for this tab, so a list opens where it was after a form post.
  function pagers() {
    var body = document.body, sizes = [10, 25, 50, 100];
    function txt(k, d) { return body.getAttribute("data-pg" + k) || d; }
    function store(key, v) {
      try { if (v === undefined) return JSON.parse(sessionStorage.getItem(key) || "null"); sessionStorage.setItem(key, JSON.stringify(v)); } catch (e) { return null; }
    }
    function norm(t) { return (t || "").toLowerCase().replace(/\s+/g, " "); }
    function rowsOf(el) {
      var list;
      if (el.tagName === "TABLE") list = Array.prototype.slice.call(el.tBodies).reduce(function (a, b) { return a.concat(Array.prototype.slice.call(b.rows)); }, []);
      else if (el.tagName === "UL" || el.tagName === "OL") list = Array.prototype.slice.call(el.children).filter(function (c) { return c.tagName === "LI"; });
      else list = Array.prototype.slice.call(el.querySelectorAll("[data-pager-item]")).filter(function (c) { return c.parentNode === el; });
      return list.filter(function (r) { return !r.hasAttribute("data-pager-fixed"); });
    }
    all("[data-pager]").forEach(function (el, idx) {
      var rows = rowsOf(el), base = parseInt(el.getAttribute("data-pager"), 10) || 10;
      if (rows.length <= base) return;
      rows.forEach(function (r) { r._pgText = norm(r.textContent); });
      var key = "pg:" + location.pathname + ":" + (el.id || (el.closest("[id]") || {}).id || "") + ":" + idx;
      var st = store(key) || {};
      var size = sizes.indexOf(st.n) >= 0 || st.n === base ? st.n : base, page = st.p || 1, q = st.q || "";
      var anchor = el.closest(".table-wrap") || el;
      var bar = document.createElement("div"); bar.className = "pager-bar";
      var input = document.createElement("input");
      input.type = "search"; input.className = "pager-q"; input.placeholder = txt("search", "Search"); input.value = q;
      input.setAttribute("aria-label", txt("search", "Search")); input.autocomplete = "off"; input.spellcheck = false;
      var count = document.createElement("span"); count.className = "pager-count muted small"; count.setAttribute("aria-live", "polite");
      bar.appendChild(input); bar.appendChild(count);
      var foot = document.createElement("nav"); foot.className = "pager-foot"; foot.setAttribute("aria-label", txt("nav", "Pages"));
      var nums = document.createElement("div"); nums.className = "pager-nums";
      var pick = document.createElement("select"); pick.className = "pager-size"; pick.setAttribute("aria-label", txt("size", "Rows per page"));
      (sizes.indexOf(base) >= 0 ? sizes : [base].concat(sizes)).forEach(function (n) {
        var o = document.createElement("option"); o.value = String(n); o.textContent = txt("per", "{n} / page").replace("{n}", n);
        if (n === size) o.selected = true; pick.appendChild(o);
      });
      foot.appendChild(nums); foot.appendChild(pick);
      var none = document.createElement("p"); none.className = "muted pager-none"; none.hidden = true; none.textContent = txt("none", "Nothing matches the search.");
      anchor.parentNode.insertBefore(bar, anchor);
      anchor.insertAdjacentElement("afterend", foot);
      foot.insertAdjacentElement("beforebegin", none);
      function btn(label, p, cur, aria) {
        var b = document.createElement("button"); b.type = "button"; b.className = "ghost pager-btn" + (cur ? " on" : "");
        b.textContent = label; if (aria) b.setAttribute("aria-label", aria);
        if (cur) b.setAttribute("aria-current", "page");
        if (p === null) b.disabled = true; else b.addEventListener("click", function () { page = p; draw(true); });
        nums.appendChild(b);
      }
      function draw(moved) {
        var words = norm(q).trim().split(" ").filter(Boolean);
        var hit = rows.filter(function (r) { return words.every(function (w) { return r._pgText.indexOf(w) >= 0; }); });
        var pages = Math.max(1, Math.ceil(hit.length / size));
        if (page > pages) page = pages;
        if (page < 1) page = 1;
        var from = (page - 1) * size, to = Math.min(hit.length, from + size), shown = hit.slice(from, to);
        rows.forEach(function (r) { r.hidden = true; });
        shown.forEach(function (r) { r.hidden = false; });
        count.textContent = hit.length ? txt("of", "{a}–{b} of {n}").replace("{a}", from + 1).replace("{b}", to).replace("{n}", hit.length) +
          (words.length ? " · " + txt("total", "{n} in total").replace("{n}", rows.length) : "") : "";
        none.hidden = hit.length > 0;
        nums.textContent = "";
        btn("‹", page > 1 ? page - 1 : null, false, txt("prev", "Previous page"));
        var list = [];
        for (var i = 1; i <= pages; i++) if (i === 1 || i === pages || Math.abs(i - page) <= 1) list.push(i);
        var last = 0;
        list.forEach(function (i) {
          if (i - last > 1) { var gap = document.createElement("span"); gap.className = "pager-gap muted"; gap.textContent = "…"; nums.appendChild(gap); }
          btn(String(i), i, i === page, txt("page", "Page {n}").replace("{n}", i)); last = i;
        });
        btn("›", page < pages ? page + 1 : null, false, txt("next", "Next page"));
        foot.hidden = hit.length <= size && size === base;
        store(key, { q: q, p: page, n: size });
        if (moved) {
          var top = bar.getBoundingClientRect().top;
          if (top < 0) bar.scrollIntoView({ block: "start", behavior: reduce ? "auto" : "smooth" });
          if (!reduce && window.Motion && shown.length) window.Motion.animate(shown, { opacity: [0, 1], y: [4, 0] }, { duration: 0.25, delay: window.Motion.stagger(0.015) });
        }
      }
      var t = null;
      input.addEventListener("input", function () { clearTimeout(t); t = setTimeout(function () { q = input.value; page = 1; draw(false); }, 120); });
      input.addEventListener("keydown", function (e) { if (e.key === "Enter") e.preventDefault(); });
      pick.addEventListener("change", function () { var first = (page - 1) * size; size = parseInt(pick.value, 10) || base; page = Math.floor(first / size) + 1; draw(true); });
      // A link to a row (#id) that sits on another page opens that page.
      if (location.hash.length > 1) {
        var target = document.getElementById(decodeURIComponent(location.hash.slice(1)));
        var at = target ? rows.filter(function (r) { return r === target || r.contains(target); })[0] : null;
        if (at) { q = ""; input.value = ""; page = Math.floor(rows.indexOf(at) / size) + 1; }
      }
      draw(false);
    });
  }

  // Cron schedule picker (CRON-02): show only the fields of the chosen kind and say the schedule in plain words.
  function cronpick() {
    all("[data-cronpick]").forEach(function (box) {
      var every = box.querySelector("select[name=every]"), say = box.querySelector("[data-cronsay]");
      if (!every || !say) return;
      function val(n) { var e = box.querySelector("[name=" + n + "]"); return e ? e.value : ""; }
      function fmt(t, a) {
        var i = 0;
        return (t || "").replace(/%(02)?d|%s/g, function (m) { var v = a[i++]; return m === "%02d" ? ("0" + v).slice(-2) : String(v); });
      }
      function draw() {
        var kind = every.value;
        Array.prototype.forEach.call(box.querySelectorAll("[data-for]"), function (el) {
          el.hidden = el.getAttribute("data-for").split(" ").indexOf(kind) < 0;
        });
        // A field is sent only when neither it nor a part around it is hidden.
        Array.prototype.forEach.call(box.querySelectorAll("input, select"), function (i) {
          if (i !== every) i.disabled = !!i.closest("[hidden]");
        });
        var two = function (v) { return ("0" + v).slice(-2); }, time = two(val("hour")) + ":" + two(val("minute")), text = "";
        if (kind === "minutes") text = val("n_min") === "1" ? fmt(say.dataset.minute, []) : fmt(say.dataset.minutes, [val("n_min")]);
        else if (kind === "hours") text = val("n_hour") === "1" ? fmt(say.dataset.hourly, [val("minute")]) : fmt(say.dataset.hours, [val("n_hour"), val("minute")]);
        else if (kind === "daily") text = fmt(say.dataset.daily, [time]);
        else if (kind === "weekly") {
          var days = Array.prototype.filter.call(box.querySelectorAll("input[name=day]"), function (c) { return c.checked; })
            .map(function (c) { var s = c.parentNode.querySelector("span"); return s ? s.textContent : c.value; });
          text = days.length ? fmt(say.dataset.weekly, [days.join(", "), time]) : "–";
        } else if (kind === "monthly") {
          text = fmt(say.dataset.monthly, [val("date"), time]);
          if (parseInt(val("date"), 10) > 28) text += " " + say.dataset.short;
        } else text = fmt(say.dataset.custom, [val("schedule").trim() || "…"]);
        say.textContent = text;
      }
      box.addEventListener("change", draw);
      box.addEventListener("input", draw);
      draw();
    });
  }

  document.addEventListener("DOMContentLoaded", function () { pagers(); logo(); entrances(); bars(); counters(); dash(); copy(); job(); stack(); confirms(); uploads(); editor(); menus(); envEdit(); busy(); go(); cronpick(); passkeys(); reveal(); eyes(); updater(); toasts(); });
})();
