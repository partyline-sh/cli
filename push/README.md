# Partyline push

A separate, opt-in Cloudflare Worker. The phone registers a provider token and
passes the returned handle and send secret to its Mac over the paired channel.
The Mac calls `/send` only after its mailbox accepts an alert-worthy message.
No relay, Mac or mobile code is changed here. Callers must negotiate `mailbox`
and enable delivery before using this service; this Worker cannot verify a
mailbox upload or decide whether a turn has finished.

## API

HTTPS POST with `Content-Type: application/json`. Bodies and headers are each
limited to 4 KiB, including streamed bodies regardless of Content-Length.
Query parameters and extra JSON fields are refused. Responses are never cached.

| Path | JSON body | Success |
| --- | --- | --- |
| `/register` | `{"provider":"apns" or "fcm","token":"..."}` | 201 `{handle,secret}` |
| `/send` | `{handle,secret,conversation}` | 200 `{}` |
| `/delete` | `{handle,secret}` | 200 `{}` |

`handle` is 66 lowercase hexadecimal characters: a two-character storage shard
plus 32 random bytes. `secret` is 32 random bytes, encoded as 64 lowercase hex
characters, returned once. `conversation` is a 64-character lowercase SHA-256
hex digest of the conversation identity, computed by the caller. Send no session
name, title, message text or other message fields. The phone must save its
credentials securely so it can delete the registration later.

APNs tokens are exactly 64 hex characters (normalized to lowercase); FCM tokens
are 1–2048 ASCII letters, digits or `_ : . -`, without spaces. Re-registering an
active provider/token returns 409, including from a different address. It never
returns or rotates another registration's credentials. Delete the old registration
before registering that token again. A lost send secret cannot be recovered here.

Registration is limited to ten valid registration attempts per rolling hour per
Cloudflare-supplied client address; IPv6 addresses share a /64. Missing/invalid
addresses share one conservative bucket. Duplicate-token attempts consume quota.
IP addresses are not stored: an address digest routes to a count-only limiter.
Do not put this Worker behind a proxy that replaces CF-Connecting-IP with a
caller-controlled header.

Each token has at most one alert per conversation per 60 seconds and 60 alerts
per rolling hour across all conversations. Reservations are persisted before
provider I/O and survive restart. Failed/uncertain attempts consume quota too,
so retries cannot exceed the cap. A retry must respect both limits; opening the
phone still catches up from its mailbox. Rate-limit metadata expires after an
hour, using alarms as well as request-time pruning.

Status codes: 400 invalid request, 401 unknown handle or wrong secret, 404 unknown
route, 405 wrong method, 409 token already registered, 410 dead token (registration
removed), 413 oversized body, 415 wrong content type, 429 quota reached, 431
oversized headers, 503 provider/configuration failure. Errors contain no details.
Deletion removes the token, handle and secret hash. Hashed phone/conversation
rate-limit digests expire after an hour; keeping them until then prevents a
delete/re-register cycle from resetting the phone quota. An already in-flight
provider call can still finish after deletion.

## Worker secrets

Use this package's wrangler.jsonc and set values with `wrangler secret put NAME`.
Use the Wrangler version already installed by relay; no dependency installation
is needed for this step. Do not put credentials in vars, source, local fixtures,
request fields or logs. All secret strings are trimmed before use.

APNs secrets:

- `APNS_KEY`: Apple's complete PKCS#8 PEM `.p8` signing key, with real newlines.
- `APNS_KEY_ID`, `APNS_TEAM_ID`, `APNS_TOPIC`: key ID, team ID and app bundle ID.
- `APNS_SANDBOX`: optional `true` for development tokens; otherwise production.

FCM secrets:

- `FCM_PROJECT_ID`: Firebase project ID with the HTTP v1 messaging API enabled.
- `FCM_CLIENT_EMAIL`: service-account email authorized to send FCM messages.
- `FCM_PRIVATE_KEY`: that account's complete PKCS#8 PEM RSA key, real newlines.

Only the selected provider needs configuration. APNs uses ES256 provider JWTs
reused for 50 minutes within the object's lifetime. FCM uses an RS256 service
account assertion to obtain a short-lived OAuth access token, held only in memory
and refreshed before expiry. Requests have a ten-second timeout and refuse
redirects. Provider error responses are bounded to 4 KiB and never returned to
callers or logged.

APNs receives a fixed Partyline alert, `New activity is available.`, with
`mutable-content: 1`. Android FCM receives only a data payload:
`{"body":"{\"partyline\":\"activity\"}"}`. Expo 58 maps `data.body` to the
background task's `data.dataString`; a top-level FCM notification would prevent
headless handling when terminated. The Android task shows the same fixed alert
locally and downloads ciphertext before acknowledgement. It never receives message
text or pairing keys in a push.
Pending alerts expire after one hour on both providers, with the fixed collapse
identifier `partyline-activity` per app/device. New generic activity replaces older
alerts; the phone fetches all pending messages from its mailbox. Expiration and
collapse do not guarantee delivery. No conversation digest or handle is forwarded. APNs 410/BadDeviceToken and FCM's
typed UNREGISTERED response remove the registration; configuration/authentication
errors and generic FCM 404 responses retain it.

## Storage and privacy

SQLite Durable Objects, partitioned into 256 token shards, store provider tokens,
random handles, SHA-256 secret hashes, and short-lived phone/conversation digests and
attempt times for limits. Duplicate tokens always route to the same shard.
Separate address objects store only attempt times. Provider keys stay in Worker
secrets; minted credentials stay in memory. There is no filesystem persistence,
message store, analytics binding, application logging, tail consumer, or enabled
Worker log/trace collection. Cloudflare storage permissions and backup retention
are platform-managed; local POSIX modes do not apply to Durable Object storage.
If handling a key file locally, use folders 0700 and files 0600. The service's
logical deletion does not purge Cloudflare's platform backups.

## Validation

`tools/loop-checks/check.sh push` runs TypeScript and the Workers Vitest suite
using relay's existing packages in the repository check container. Tests disable
real network access and fake providers through `Provider` or an injected HTTP
transport. They use ephemeral Workers storage, no home directory or tmux.
The pinned relay test pool uses workerd 2024-12-30; deployment uses the date in
wrangler.jsonc. Its older config parser warns about `traces` and `persist`; these
fields are supported by relay's installed deployment Wrangler schema and checked
by the policy test. No deployment or live account change is part of this step.

Primary protocol references: [Apple requests](https://developer.apple.com/documentation/usernotifications/sending-notification-requests-to-apns),
[Apple responses](https://developer.apple.com/documentation/usernotifications/handling-notification-responses-from-apns),
[FCM HTTP v1](https://firebase.google.com/docs/cloud-messaging/send/v1-api),
[FCM errors](https://firebase.google.com/docs/cloud-messaging/error-codes), and
[Workers constant-time comparison](https://developers.cloudflare.com/workers/runtime-apis/web-crypto/#timingsafeequal).

Unverified until live testing: Will APNs accept this Worker's HTTP transport and
signing configuration? Will a physical phone's notification extension fetch while
locked or force-quit? Will production FCM IAM and OAuth configuration authorize
sends? Will the selected quotas and 256 shards accommodate measured traffic?
Provider acceptance is not proof of delivery to a device. APNs requires HTTP/2;
[the workerd maintainers describe production proxy support](https://github.com/cloudflare/workerd/issues/4841)
and a local-runtime HTTP/2 limitation. Local mocks cannot prove that transport.
