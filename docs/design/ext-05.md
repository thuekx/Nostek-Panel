# EXT-05 — delegated user management for extensions

Status: BUILT v1.71.0 (2026-12-06). Builds on EXT-01 (extension points) and ACT-01 (act as a user).

## Why
A program built on the panel may let a user that is not an admin look after other users: for example someone who
sells hosting to their own customers makes logins for them, locks them when they stop paying and helps them by
acting as them. Until now `Host.NewUser`, `Host.SetLocked`, `Host.DeleteUser` and `Host.ActAs` worked only for an
admin.

## What
- `ext.Extensions.MayMakeUser func(manager User, role string) bool`: when it returns true, a signed-in user that is
  not an admin may call `Host.NewUser` for that role. The new user is in the manager's organisation. An admin is
  never made this way.
- `ext.Extensions.Manages func(manager, target User) bool`: when it returns true, a user that is not an admin may call
  `Host.SetLocked`, `Host.DeleteUser` and `Host.ActAs` for target. An admin and the manager itself are never a target;
  a target the hook refuses answers "not found", like an unknown user.
- Acting keeps ACT-01's rules: two-factor login, one hour, the user's sign-in secrets stay the user's, every page shows
  who acts, every audit entry names the acting user. The acting session also ends as soon as the hook no longer
  says the manager manages the user.
- Wording: the banner reads "You are acting as X (signed in: Y)" and audit entries "(acting: Y)", since Y need not
  be an admin.
- Both hooks nil (the free panel, or an extension that does not set them): nothing changes; only admins manage
  users.

Nothing new appears in the panel by itself.

## Tests
`panel/internal/web/ext_test.go` `TestExtensionDelegatedUsers`: no user made without the hook's consent; only the
allowed role; never an admin, itself or another manager's user; lock and act for its own user; acting ends when the
hook stops agreeing; audit lines. `TestExtensionActAs` and `TestExtensionAccounts` keep the admin path.
