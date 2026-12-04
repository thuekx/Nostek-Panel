# HELP-03: the guide as one export document (v1.68.0)

Roadmap 17, decision HELP-3 (2026-12-04). Builds on HELP-02 (articles with fixed codes, both languages).

## Why
A help center that collects the guides of several apps (for Nostek: the Control Center and the client portal) reads
each app's guide as one JSON document in a shared format, `nostek-help/1`, once a day. The panel answers with its
own articles (`NP-…`), so the help center never has to copy them by hand and always shows the release that runs.

## Access
- New kind of API key, **Guide only** (Settings → API keys): its only right is `help`. It reads
  `GET /api/v1/help/export` and nothing else; every other call answers 403. The rights and website choices of the
  form are ignored for it. The key is shown once, stored as sha256, revocable, may be limited to addresses, and its
  creation is an audit row without the key (as every API key, API-01).
- A key of the kind **Panel** has no `help` right: the export answers it 403. No key or a revoked, expired or wrong
  key: 401.
- The answer carries `Cache-Control: private, no-store`.

## Document
`{schema: "nostek-help/1", product: "NP", app_version, generated_at (UTC), tiers: ["pengguna", "admin"],
articles: [...], changelog: [...]}`, and only these fields.

| Field of an article | From |
|---|---|
| `id` | the article's code (`NP-…`, unique, TestHelpCheck) |
| `tingkat` | `user` → `pengguna`, `admin` → `admin` (the panel has no other tiers) |
| `judul`, `body_md` | title and Markdown text below it, per language (`<slug>.md` = en, `<slug>.id.md` = id) |
| `untuk_text` | "All panel users" / "Server admins" |
| `menu` | the panel pages the article belongs to (`{id}` = a website) |
| `galat` | the error codes it explains (`helperr.go`) |
| `kata_kunci` | the header keywords, in both languages |
| `terkait` | other exported articles it links to |
| `diperbarui` | the date of the running release (articles ship with each release) |

`changelog`: one entry per release of CHANGELOG.md (`date`), one item per top-level point; kind from the section
(Added = `baru`, Changed = `ubah`, Fixed = `perbaikan`, Security = `keamanan`, other = `lain`); the CHANGELOG is
English, so both languages carry the English text.

The reader refuses an article whose text looks like it holds a password, token or key (`password: x` and the
like); `TestHelpExport` runs the same check on every article, so such a sentence fails before a release.

## Tests
`TestHelpExport`: 401 without or with a wrong or revoked key, 403 for a Panel key, a guide key gets 403 on the other
calls, the head and every article hold only the contract's fields, ids unique `NP-…`, tiers, both languages with
their own text, limits (title 200, body 40 000, 5 MB), no text the reader would refuse, related ids exist, known
changelog kinds, audit row without the key. `TestChangelogOut` covers the CHANGELOG parsing.
