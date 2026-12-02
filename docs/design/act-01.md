# ACT-01 — act as another user (extension point)

Status: BUILT v1.57.0 (2026-12-02). Roadmap slot 15q. For programs built on the panel (`panel/ext`); the panel
itself never offers it.

## What
An admin can open the panel as another user of its organisation, to see what that user sees and fix a setting
for them, then go back to its own account.

- Only an admin signed in as itself with two-factor login may act, only as a user that is not an admin, is not
  locked and belongs to the same organisation.
- Every page shows a banner "You are acting as <user> (admin <admin>)" with **Return to my account**.
- Every audit entry made while acting is written under the user and ends with "(acting admin <admin>)"; starting
  and ending are audited under the admin (`user.act`, `user.act.end`).
- The user's sign-in secrets stay the user's: changing the password, passkeys or two-factor login answers
  "Not while acting as this user" (403).
- An acting session ends one hour after it began (sign in again then). It also ends when the admin is removed,
  locked or no longer an admin.
- What the user may see is unchanged: an acting admin is held to the user's rights (deny by default, EXT-01).

## How
- `ext.Host.ActAs(w, r, id)`: makes a new session for the user, marked with the admin in the table
  `session_actors` (session id, admin id), sets it as the session cookie and keeps the admin's own session cookie in
  `np_back` (HttpOnly, SameSite=Strict, one hour). The extension redirects to `/` afterwards.
- `POST /act/return`: removes the acting session and puts the admin's session back when `np_back` holds a live
  session of that same admin; otherwise the browser signs in again.
- Each request checks the acting admin again (`actorOf`): admin, not locked, same organisation, within the hour.

## Tests
`TestExtensionActAs`: an admin or unknown user cannot be acted as, a customer cannot act, the banner and the user's
view (admin pages 404), password and passkey changes refused, the audit entries name the admin, Return brings the
admin's session back, a locked user cannot be acted as, the session ends after one hour. Hand mutants (no block,
no time limit, locked user allowed, audit without the admin) are killed.
