# Evolution Go interactive compatibility patch

Base: `64f7de68a738bd9960b30bad8072fb460454f478` from tulir/whatsmeow,
integrated for Evolution Go 0.7.3-cesar.15 (2026-12-27).
This fork preserves interactive node construction and status ACK regressions.
References: tulir/whatsmeow #1235 (felps-dev), #1221 (gsdev-br), #1146 (TobyG74).
The original MPL-2.0 license and copyright notices remain applicable.

Changes: unwrap bounded/nil-safe payloads, native-flow/list nodes, explicit-node
precedence without duplicates, and no business nodes on interactive responses.
The official base's schema v16, protocol and dependency updates are retained.
Observed node attributes are experimental protocol compatibility, not an official
specification. Unit tests do not prove rendering on WhatsApp devices.

Follow-up: list business-node attributes now preserve the protobuf list type
(`single_select` or `product_list`), rather than advertising every menu as a
product catalog. Attribute lookup shares the bounded, nil-safe unwrapping path.
Regression tests exercise all supported wrappers, empty/cyclic/deep envelopes,
selection IDs/context, response formats and duplicate explicit business nodes.
This checks internal consistency; device/server acceptance still needs Android,
iOS and Web validation, including real row selection and received response IDs.

Run `go build ./...`, `go vet ./...`, `go test -timeout 5m ./...` and
`go test -race -timeout 5m ./...`. Keep application references pinned to a full
immutable commit/pseudo-version. On future upstream updates, retain regression
tests and retire this patch only after equivalent behavior and device validation.

## Status ACK (Evolution Go F-025)

Production used `0a13d3117a80f33e1325e967e0a4cae800bc09f2` on the previous
base. Official commit `a2381054887e16d22428430fdc4d2b027a7f29a7` already
provides the same handler, ACK for non-newsletter status and newsletter marker.
Since upstream `06b1c29`, encrypted statuses use the common message handler.
Keep that path for payloads. A metadata-only personal status still gets an
ACK. Newsletter statuses retain IsNewsletterStatus alongside StanzaTag.
Evolution Go filters personal status events before publishing chat webhooks.
`status_ack_test.go` preserves the regression and
also verifies the ACK attempt via the disconnected transport error. It covers
media/text status without chat events and newsletter delivery with the marker.

## Notification and interactive regressions

Only a standalone empty pq_count server marker uses a debug diagnostic.
Keep regular counts and malformed markers on the normal validation path.
The interactive helpers follow the additional message wrappers supported by
the new base while retaining the depth limit and read-only traversal.

Validation uses Go 1.26.10 Linux, GOTOOLCHAIN=local, build/vet/test/race.
No WhatsApp connection, real message, production database or deployment is used.

## Hosted device sessions (Evolution Go F-045)

Based on [Adrien Didot's upstream proposal #1307](https://github.com/tulir/whatsmeow/pull/1307)
at [9ec0db9](https://github.com/tulir/whatsmeow/commit/9ec0db927e9cc5f6dee57b51f5fd2044ccbc9164),
adapted on top of fork revision `85b63fa3e82e` on 2026-12-30.
The public sender stays normalized. Direct messages and retry receipts use
the original `@hosted` or `@hosted.lid` device for session lookup, prekeys,
encryption and decryption only when it normalizes to that same sender.
A single prekey response for another address must still fail. Keep ordinary
phone-to-LID migration, group participants, callbacks and retry limits intact.

Run `go test -race -run '^TestHosted' .` and the full checks above.
[Offline regressions](hosted_session_test.go) use synthetic peers, an in-memory
store and a disconnected client. They verify address selection and event
delivery inside the client. Device delivery still requires separate validation.
When syncing upstream, retire this adaptation only after equivalent behavior
passes these tests. Preserve the interactive, status ACK, pq_count,
[identity recovery](identity_retry_test.go) and [group key](group_sender_key_test.go)
regressions.

## Per-client session outcomes (Evolution Go F-047)

Based on fork `618a520a14cb` with upstream `64f7de68a738` and libsignal v0.2.3.
An opted-in client logger implements [SessionDecryptionLogger](session_diagnostics.go).
The observer lives for one incoming direct encrypted element, including those
carried in a status or group. It delegates storage unchanged and observes the
promotion of a previously archived state by reference. A new session alone
does not count. Report recovery only after transaction and padding checks.
An outcome describes one decryption, never delivery or loss. The callback
contains fixed classifications only. No change to identity checks, group
keys, retry policy, ACKs, events or clients using a standard logger.

Run `go test -race -run '^TestSessionDiagnostics' .` and the full checks above.
[Offline tests](session_diagnostics_test.go) exercise delayed messages between
synthetic peers, a failed commit, scope classification and unrelated errors.
Review the state promotion contract on libsignal upgrades. Replace this adapter
when upstream supplies equivalent per-client outcomes and these tests pass.

## Newsletter diagnostics and AppState progress (Evolution Go F-048, F-049)

Based on fork `693b29f5d2ff` and upstream `64f7de68a738`, reviewed 2026-12-31.
[NewsletterIssueLogger](newsletter_diagnostics.go) reports missing, nested,
unexpected and malformed plaintext without exposing channel IDs or bodies.
Only missing content on a message explicitly marked as a revocation is
expected. Keep the ACK and existing dispatch of byte slices, including empty
slices. Never infer deletion from absence or manufacture a message.
[Offline tests](newsletter_diagnostics_test.go) cover both stanza types.

[ProgressLogger](appstate/progress.go) is optional. The AppState sublogger
takes precedence over the root logger. [Inheritance tests](appstate_logger_test.go)
cover both paths and the default logger. A stored patch or snapshot is reported
after the final storage call. On a partial batch failure the version is the
last completed checkpoint. A valid
patch with a tolerated LTHash mismatch is distinct from a rejected patch.
Keep upstream verification, retries, rate limits and recovery policy intact.
Do not call sync APIs from this callback. [Tests](appstate/progress_test.go)
cover sequential progress, write failure, rejected patches, gaps and snapshots.
Run the complete build, vet, test and race checks above. These local tests do
not demonstrate live device delivery. Retire each hook when upstream offers
equivalent per-client diagnostics with the same regression coverage.

## Group retry receipts (Evolution Go F-041)

Reviewed 2026-12-31 against fork `ab8d8d31cb9f` and upstream `64f7de68a738`.
An optional [GroupRetryLogger](group_retry_diagnostics.go) distinguishes
`missing_sender_key` from `missing_key_state` on incoming group skmsg failures.
The observer receives fixed categories, a bounded attempt and a prekey failure
flag. It receives no addresses, payloads, keys, errors or message identifiers.
The outcomes are `handler_failed`, `limit`, `identity_failed`, `send_failed`
and `submitted`. A local submission cannot confirm a readable response.
Prekey lookup can fail while the existing receipt still goes out.
Keep the retry budget, ACK order, phone policy and event JSON unchanged.
Other errors and clients without the observer retain their original logging.

Run `go test -race -run 'TestGroupRetry|TestMissingGroupSenderKey|TestGroupKeyClassification' .`
and the full checks above. [Receipt tests](group_retry_diagnostics_test.go)
use a fake transport. [Group tests](group_sender_key_test.go) also exercise
the handler and disconnected client. Retire the hook once equivalent typed
per-client outcomes and these regressions are covered upstream.

### Ignored groups (Evolution Go F-041)

Reviewed 2026-12-31 against fork `902f580df7fd` and upstream `64f7de68a738`.
The optional [SkipGroupKeyRetry](client.go) callback runs per client after
event dispatch, only for the two typed group key failures above. Install
it before connecting and read live settings safely. Nil or false keeps
the original behavior. True reports `skipped` with attempt zero before
counting, scheduling a phone request, generating prekeys or sending the
[receipt](retry.go). ACKs, key distribution, direct encrypted elements,
broadcasts and retries of outgoing messages remain independent.

Run the checks above. The offline tests cover both ACK modes, a live policy
change, retry budgets and unrelated receipts. Retire the hook when upstream
supports equivalent filtering with the same isolation and ACK guarantees.
