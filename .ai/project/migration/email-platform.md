# Application-wide email reliability

User-selected provider: **SendGrid**. Current transport supports verified STARTTLS SMTP using its SMTP API-key credentials; the Web API, signed event webhook and suppression integration remain distinct follow-ups. See [shared RFP delivery/archive](rfp-mail-archive.md).

User priority, 2026-12-15: email is business-critical throughout the new application. Improve the old queue's architecture, reliability, visibility and performance; do not merely reproduce it faster or build independent senders for each screen. This takes priority over the next unrelated screen increment.

## Assessment and current boundary

A database outbox and background worker remain an appropriate modern pattern. The verified weaknesses in the original implementation include mutable sent timestamps used for requeue, preparation counted as sent, insufficient distinction between rejection and unknown SMTP outcomes, GET mutations, per-employee SMTP credentials and incomplete durable attempt history. Query/index/pagination improvements help throughput but cannot repair those semantics.

The native confirmation implementation supplies transactional preparation/approval, current-task checks, immutable exact MIME, private recipient envelopes, encrypted TLS SMTP configuration, leases/fencing, stage/outcome history, cancellation and reviewed recovery. It has disposable PostgreSQL/race and local trusted TLS/browser acceptance. These safeguards apply to holds/reconfirmation and the new shared RFP delivery adapter. Invitations, agreements, production/POP requests, reminders and other native purpose adapters still require explicit integration. The historical PHP queue is imported as non-dispatchable source evidence; physical attachment assets remain separately tracked. No production-wide reliability or full legacy-mail parity is claimed.

The current confirmation worker runs inside the persistent web service. The [proposal Email Queue increment](proposal-email-queue.md) adds reviewed future scheduling and an explicitly approved budget of zero to five automatic retries for confirmed temporary non-acceptance. Exponential delay/jitter, live preflight, response deadlines, exhaustion history and unknown-outcome isolation apply. An independent supervised production worker and broader purpose adapters remain follow-ups.

## Required shared architecture

- One application email service with common message, recipient, attachment/version, delivery job, attempt/event and receipt contracts. Feature services prepare typed intent and own authorization/content/freshness rules; transport and queue mechanics are shared. Default location is `app/`, not a new business-specific framework module.
- One transactional outbox boundary: create business facts and notification intent atomically. Never send before commit, hold a transaction during network I/O or interpret queue insertion as delivery. Idempotency keys cover business purpose/record/version/recipient, with explicit intentional-reminder semantics.
- Reuse and migrate the working confirmation path through adapters. Preserve existing message IDs, exact bytes, checksums, attempts, permissions and actor evidence; do not silently rewrite issued evidence or copy the entire confirmation implementation for each email type.
- Support verified SMTP and a provider-neutral API adapter. Provider API dispatch/reconciliation may use provider-supported idempotency keys and receipt lookups. Do not switch providers after an uncertain attempt without reconciliation. A Message-ID alone does not guarantee recipient-side duplicate suppression.
- Distinguish prepared, scheduled, approved/eligible, queued, claimed, submission intent, provider acceptance, observed downstream delivery, bounce, complaint, blocked, cancelled, failed and unknown. Only record inbox/delivery/read claims supported by actual evidence. SMTP acceptance is not a human read.
- Apply review by purpose: staff correspondence/bulk campaign requests use explicit recipient/content review; authorized transactional actions such as invitation/security notifications can enqueue automatically under their own policy. Do not require a human to approve every routine system email.

## Reliability and operations

- Automatically retry only proven temporary non-acceptance, with bounded exponential backoff/jitter, a maximum attempt/age budget and reasoned exhausted-job review. Permanent rejections and invalid/suppressed recipients require correction. Unknown outcomes and expired transport intents remain isolated until provider evidence or explicit staff recovery.
- Durable claims, token fencing, current eligibility/deadline checks, graceful shutdown and restart recovery. Supervise workers independently of terminal/browser sessions and, for production, independently of web-request availability. Detect old queued jobs, missing heartbeats, expired claims and growing failure/unknown backlogs.
- Priorities/fair scheduling separate urgent transactional notices from large campaign batches. Provider/account/domain limits and backpressure remain global across replicas; raising concurrency is not the default remedy for delivery failures.
- Provider callbacks require authenticity verification, replay protection, deduplication and order-safe event handling. Retain the provider's event ID, message binding and occurrence/receipt times. Add bounce/complaint suppression and purpose-appropriate recipient preferences; do not blindly retry suppressed recipients.
- Dashboard and alerts expose oldest queue age, success/rejection/unknown rates, retries, worker health, provider latency and per-purpose backlog. Keep business notification delivery observable even if the mail transport is unavailable, using appropriate non-email operational alerts.
- Configure sender domains and verify live relay credentials, SPF/DKIM/DMARC and bounce handling before production activation. Tests must use local/provider fixtures unless a real delivery is explicitly authorized.

## Business UX and data

- Campaign/vendor/contact/global views share the same searchable, bounded history and message IDs. Show who prepared/approved/cancelled/retried/resolved each message, exact recipients, sender/reply-to, scheduled/attempt/acceptance times, original versus replacement versions and clear recovery actions.
- Sender identities and any To/CC/BCC/staff-copy choices are explicit, validated, permission-scoped and visible in review/audit. Preserve the old coordination intent without importing employee SMTP passwords or adding hidden recipients. Keep vendor companies isolated.
- Attachments reference immutable authorized file versions from the existing private catalog; freeze bytes/checksums before dispatch. Do not silently attach later revisions. Address changes and stale business data require the correct reviewed replacement rather than mutation of an already-issued message.
- Keep hot queue rows/indexes small. Bodies, exact MIME and attachment bytes are immutable cold content, fetched only for dispatch/detail/download. Evaluate private blob storage/deduplicated content references before importing the multi-gigabyte legacy archive; do not load message bodies in queue list queries.
- Preserve every original queue/type/batch/attachment/history record, including deleted/failed rows and unknown historical actors. Keep source sent/open/manual flags as source evidence, not fabricated native transport or human-read events. Never replay historical messages automatically.

## Acceptance before calling email application-wide

Inventory each original email type and native preparation point, map its recipients/permissions/templates/attachments/deadlines/history and migrate one connected workflow at a time onto the shared service. Verify known failure/backoff, lost acknowledgments, provider/callback outages, concurrency and restarts, revoked permissions, stale data, suppression, attachments and large queues using independent expected outcomes. Require live installation/domain acceptance and alert/recovery verification before production cutover. A fast queue page or one successful SMTP fixture is not full deliverability acceptance.

References: [transactional outbox guidance](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html), [SMTP acceptance responsibilities](https://www.rfc-editor.org/rfc/rfc5321#section-4.2.5). Provider-specific behavior must be verified against the selected provider when implemented.
