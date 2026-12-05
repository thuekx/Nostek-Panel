# EXT-04 — an extension's own API, set password, one-time sign-in link, optional two-factor login

Status: BUILT v1.69.0 (2026-12-05). Builds on EXT-01 (extension points), API-01 (API keys) and ACT-01.

## Why
A program built on the panel that hosts other people must be driven by the systems those hosting providers already
use, such as a billing system: make a login when an order is paid, change its password, lock it when a bill is late,
and let the customer jump from the billing's client area into the panel without typing a password again. Until now
an extension could only add pages behind the browser session, so nothing outside could call it, and every user had
to set up two-factor login at the first sign-in, which many hosting customers never do.

## What
- **Extension API** (`ext.Extensions.API`): JSON routes served at `/api/v1/x/<name><path>`, methods GET, POST, PUT and
  DELETE. A call needs an API key of the new kind **Extension** (right `ext`); every other key gets 403, an Extension
  key gets 403 on every other API route, and only a key made by an admin may call (the API keys page is admin-only).
  Address list, expiry, rate limits and the 401/403/429 answers are API-01's. Body at most 1 MB. Inside the handler
  `Host.User(r)` is the key's admin; `Host.Audit` and the user changes of `Host` are written to the audit log with
  "(API key NAME)". The kind is offered on the API keys page only when an extension has API routes.
- **`Host.SetPassword(r, id, password)`**: a new password (at least 12 characters) for a user that is not an admin;
  the user is signed out everywhere. Audit `user.password_set`, never the password.
- **`Host.LoginLink(r, id)`**: a one-time sign-in link path `/login/link/<token>` for a user that is not an admin and
  not locked; it works once and within 60 seconds (`tokens` table, kind `login`, stored as a hash). Opening it signs
  the user in as a password would: a user with two-factor login on is asked for its code, one that must set it up
  goes to the set-up. Answer header `Referrer-Policy: no-referrer`; a used, expired or locked user's link answers 410.
  Audit `user.login_link` (who made it) and `login.ok` / `login.link` (its use); login history "one-time link".
- **`ext.Extensions.TwoFactorOptional(u)`**: when it says yes for a user that is not an admin, that user signs in with
  the password (or a link) alone unless it turned two-factor login on itself; the profile shows "Turn on two-factor
  login", and the set-up page has "Not now". Admins always need two-factor login; nil keeps it required for everyone.

Nothing changes in a panel without an extension: no new menu, button or key kind.

## Tests
`panel/internal/web/ext4_test.go`: bad API routes refused; the plain panel offers no Extension kind and refuses it;
no key 401, Panel and Guide keys 403, Extension key 403 on the panel API, unknown route or method 404, the session
cookie refused; user made with a password (short refused), no password or link for an admin; link once only, 60
seconds, no-referrer, half session until two-factor login with it required; with it optional the password and the
link sign straight in, profile and set-up offer turning it on; a user with it on is asked its code; a new password
signs out; a locked user's link and new links refused; audit names the key and holds no key, password or link.
