# AGA fork of mautrix-slack

Base: upstream tag `v0.2610.0` (v26.10, the release AGA Chat runs). Branch `aga/main` = that tag plus AGA changes.

## Sign in with Slack (`oauth` login flow)

Slack's device-bound sessions (Chrome/Edge sign-ins since 2026-11-16) make the copied browser token + `d` cookie
login fail with a 403 outside that browser. This fork adds a login with the person's own **user OAuth token**
(`xoxp-`), which the AGA app gets from Slack's OAuth v2 flow ("Connect with Slack" button) and hands to the bridge
through the provisioning API (`POST /v3/login/start/oauth`, field `user_token`).

- Web API calls run as the person with their xoxp token (public files API for uploads; read receipts via
  `conversations.mark`; no typing notifications, which need RTM).
- Real-time events: RTM does not accept xoxp tokens, so the bridge opens **one** Socket Mode connection with the
  Slack app's app-level token (`network.oauth.app_token`, `xapp-`). Slack load-balances an app's events across all
  of its sockets, so logins never open their own. Each event is looked up with `apps.event.authorizations.list`
  and delivered only to the connected logins Slack lists; if that lookup fails the event is dropped (never guessed).
- The flow is offered only when `network.oauth.app_token` is set. Empty = upstream behaviour, unchanged.

## Releases

Push a tag `v0.2610.0-aga.N`; `.github/workflows/aga-release.yml` builds `mautrix-slack-amd64` (goolm, cgo sqlite)
and attaches it with its sha256. Pin it in AGA-Imports-Org/work `ops/slackclient/release.json`.

License: AGPL-3.0, same as upstream. This repo is the corresponding source for the build AGA runs.
