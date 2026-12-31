# Stored-message format v1

This package provides the codec and a lazy Mac outbox. It performs no logging,
transport or capability advertisement. Reopening an authenticated envelope is intentional.

`NewOutbox(relayState)` creates no files. `Queue` requires both `Mailbox` and
`Enabled` for each trusted recipient and filters excluded conversation IDs before
any storage. The caller supplies the settings exclusions; `remoteQueueMessages`
is the Mac boundary that loads them. The watcher collects opted-in sessions and uploads encrypted batches in a separate
worker. Authenticated delivery commands persist opt-in, token digest registration
intent and per-conversation mute settings in the private phones.json store.

The only new plaintext store is `remote/outbox.sqlite` and its SQLite rollback
journal (0600, directory 0700). Temporary SQLite data stays in memory. Queue saves
message identity, revision hash, per-phone number and part body in one FULL-sync
transaction. Numbers are zero-padded uint64 strings so SQLite sorts the entire
wire range exactly. Duplicate revisions allocate nothing; changed bytes at the
same revision are refused. Older revisions are ignored. The recipient set at
queue time is fixed: enabling a phone later does not backfill old receipts.

`Next` seals the oldest pending part and commits the ciphertext before returning
it. Retries return exactly the saved bytes, including after an ambiguous upload.
`Accept` removes only the first sealed envelope and advances that phone atomically;
call it only after mailbox acceptance. Identity hashes remain for restart deduplication,
without message text. There is no automatic retention eviction on the Mac.
`Gap` replaces only an unsealed part, keeping its number. Sealed bytes cannot be
replaced because they may already have reached the relay. Keys remain in the existing Noise key store. Raw network errors are never stored;
the outbox retains only a fixed upload failure marker per phone.

Crash tests terminate subprocesses without cleanup after each data write and commit
in queue, seal, acceptance and gap transactions, reopen, retry, and check positions.
They exercise SQLite recovery, not power failure or physical storage guarantees.

`Seal` sends one fresh Noise_K_25519_ChaChaPoly_BLAKE2s handshake message. The 32 KiB
limit includes the 32-byte ephemeral public key and 16-byte authentication tag.
Both static keys are pinned; the public half of a Go keypair must match its private
half. A static key compromise can expose stored messages; K provides no forward
secrecy against later recipient-key compromise.

The prologue is these bytes concatenated, without separators:

1. UTF-8 `partyline-mailbox-v1` (no NUL).
2. Machine ID: uint32 big-endian byte length, then UTF-8 bytes.
3. Phone route: uint32 big-endian byte length, then UTF-8 bytes.
4. Sequence: uint64 big-endian, from 1 through 2^64-1.

Identifiers are nonempty and at most 4096 bytes. TypeScript uses `bigint` for the
sequence, never a JSON number. A prologue is supplied from trusted pairing/queue
state; it is not inferred from untrusted envelope fields.

The sequence rule requires `kind: "gap"`, although the contract's Message bullet
lists only chat/user/agent. Both codecs include gap to satisfy that rule. A gap
uses the same required fields (`v`, `conversation`, `id`, `rev`, `at`, `kind`,
`text`) and optional fields as other messages; `text` can explain why the message
is unavailable (and may be empty). The envelope context retains the original
sequence. Queue replacement and displaying the gap belong to callers.

Plaintext is zstd of a nonempty JSON array of v1 messages. `at` is a timestamp
string; `rev` is a nonnegative exact JSON integer (at most 2^53-1). Conversation and
message IDs pass through unchanged. Optional strings may be omitted; null fields
and unknown fields are refused. Decoding is bounded to 8 MiB and an 8 MiB zstd
window. Mac senders compress using the existing Go zstd library; TypeScript can
also send standards-compliant raw zstd blocks using no additional dependency.

`Split`/`split` splits text only, at Unicode boundaries. Each fragment is a normal
message with an encrypted `part: {index, total, sha256}` field: index starts at 1,
total is at most 4096, and sha256 is lowercase hex of the complete UTF-8 text.
The other fields, including the stable ID and revision, are identical in every
part. Each part is sealed in its own envelope with its own sequence. Numbering
and the digest are encrypted along with the text. Joining requires every part
exactly once, in order, with matching metadata and digest. Partial text is never
returned. An unsplit message has no part field.

The conservative 32000-byte JSON budget leaves room for raw zstd framing and Noise
overhead even for incompressible text. Metadata that cannot fit is refused. The
maximum joined text size is 8 MiB; callers must surface size errors without
skipping an allocated sequence. Batch senders must respect the same envelope
limit or send smaller batches.

`testdata/envelopes.json` contains synthetic keys and text, never real pairing
secrets. The fixed ciphertexts were produced with flynn/noise HandshakeK and fixed
ephemerals. They include compressed and raw zstd, non-ASCII context/text, uint64
sequences above JavaScript's exact-number range, two numbered parts, a gap,
leading U+FEFF text, and parts with a leading U+FEFF fragment. Go checks exact
seal bytes; both suites independently open every vector and check exact
Noise bytes. The raw vector uses TypeScript's JSON encoding and raw zstd layout.
Deterministic entropy is exposed only in the existing Noise test hook and the
unexported Go test helper; the public envelope APIs always use fresh entropy.

The Mac advertises `mailbox` in its encrypted hello. The phone must send an
encrypted hello with that capability before either command is accepted:
`{type:"delivery_set", id, data:{on:true, digest:"<64 lowercase hex>"}}` or
`{type:"delivery_mute", id, data:{conversation:"chat", on:true}}`.
Replies are `delivery_result` with the same id and `status:"ok"|"refused"`.
Setting delivery off removes the registered digest; mute never filters collection.
Registration intent survives restart and is cleared only after `{ok:true}`.
Upload errors persist as fixed markers, without response bodies or transport errors.
A batch contains at most ten envelopes, each at most 32 KiB, leaving room under
the API's 512 KiB limit after base64 and JSON encoding. Current relays accept
sequences through 2^53-1; higher allocated numbers stay queued with an error.
