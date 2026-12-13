# Email queue reliability and historical mail migration

User-reported production concern: large queues have stalled and messages can reach five failed attempts without being sent. The following findings use current source and the local snapshot; they do not establish the cause of a specific production incident.

## Measured local state

DOA has 638,086 email rows. There are 706 active, unsent, currently due rows below the five-attempt limit, with the oldest due time March 24, 2021. Another 1,735 active unsent rows have `failedAttempts=5`. IDON has 13,700 rows, zero active due rows below the threshold, and three active unsent rows at five attempts. Removed/inactive unsent rows also exist and must be retained.

These are historical/local delivery states, not evidence that these exact messages should be sent today. A stored sent timestamp is an application record of sending, not independent proof of recipient delivery.

## Current source behavior

- `EmailQueue::processQueueBatch()` selects active unsent rows with `failedAttempts<5`, oldest due first, and a default batch of 100. On a false `sendMail()` result it increments the count and schedules a fixed five-minute retry. At five failures the row disappears from normal work selection and the "remaining" due count.
- The `permanentFail` column is not part of the inspected worker selection/update rules. Retry exhaustion has no explicit dead-letter state or per-attempt provider-error history in this table.
- `cron.mail_worker.php` already has a nominal 55-second run budget, a site-specific cron lock, batch polling and a global sending-enabled check. Per-message `GET_LOCK` plus a pending recheck helps prevent simultaneous sends. Preserve that intent; do not incorrectly describe the current worker as entirely unbounded or entirely unlocked.
- The cron lock uses a local `FlockStore` under the process temporary directory, so it is not a cross-host distributed lock. Per-message MySQL locks are connection-scoped. These mechanisms do not resolve the crash window after SMTP accepts a message but before its sent timestamp commits.
- The worker loads `q.*` including message bodies and several joins before sending. It checks the deadline between messages; one SMTP operation can exceed remaining budget. A failed provider/configuration can consume retries across many messages without distinguishing a shared outage from a bad recipient.
- `sendMail()` returns a boolean and echoes PHPMailer errors; the queue row does not retain a structured cause. The inspected PHPMailer default connection timeout is ten seconds, but effective end-to-end send behavior still needs runtime tracing.
- `processSingle()` has different semantics: it can send a future-scheduled message immediately, does not apply the same global sending-enabled gate, and does not pass CC as the batch path does. Trace callers before defining the replacement's immediate-send command.
- The source contains a pending-worker compound-index migration, but neither inspected local database has `idx_email_queue_worker_pending`. Local source migrations are therefore not evidence that production has the index either.
- A bounded `EXPLAIN` on the simplified DOA claim query uses the `datetimeSent` index and filesort; IDON scans the table. The full join query/provider behavior was not benchmarked. These findings warrant investigation but do not prove an index alone will fix delivery stalls.
- Mass-mail expansion selects one approved mass message then changes its status before adding recipients; the inspected path does not use one atomic claim/checkpointed expansion transaction. A crash/concurrent runner can leave partial or duplicated recipient work.

## Email presentation and links

Refresh the email design while preserving business content, recipients, overrides, attachments, tracking and delivery behavior. Follow [email-templates.md](email-templates.md). New campaign links use direct resource IDs and an authenticated return flow; legacy keys cannot act as login credentials.

## Replacement delivery model

One `NotificationService` resolves business recipients, snapshots the message/template/version/attachments, and writes an outbox entry with the triggering business change. UI/API/workers use this same service. `EmailDeliveryService` owns transport attempts; no controller or "send single" helper bypasses scheduling, pause policy, audit or idempotency rules.

Separate narrow mutable delivery work from the full message/history content:

| Entity | Contents |
| --- | --- |
| Notification/message | Installation, business event/resource, recipient snapshot, subject/body/template version, sender/reply-to/CC, attachments, original source reference |
| Outbox/delivery job | State, priority/class, next-attempt time, attempt budget/expiry, lease/owner, correlation/idempotency key |
| Delivery attempt | Start/end, transport/provider, safe error category/code/detail, provider request/message ID, accepted/rejected/unknown outcome |
| Provider event | Delivery/bounce/complaint/open events with verified source, event dedupe, message correlation |
| Historical import record | Exact old fields/status/counters/timestamps/raw source, linked business context, explicitly ineligible for automatic dispatch |

Claim a small bounded set of job IDs using `FOR UPDATE SKIP LOCKED`, mark leases and commit quickly. Fetch message content afterward; network calls run outside the claim transaction. Lease renewal/recovery and attempt recording handle worker crashes. Use a partial index on eligible state/scheduled time/ID and separate operational dashboards from scanning the whole historical body table.

Distinguish transient network/provider throttling from permanent address/content failures and configuration/auth outages. Use exponential backoff with jitter and a time horizon appropriate to the message type, shared provider circuit breaking, explicit dead-letter/suppressed/expired states, and reasoned operator retry. A provider outage should not burn every message's attempt budget as fast as the worker can poll. Operator actions retain original attempts and create a new audited decision, rather than silently resetting `failedAttempts` to zero.

Keep transactional RFP/contract/invitation mail from starving behind bulk outreach: explicit queue classes, bounded fairness, per-provider/sender limits and due-time semantics. Preserve reply-to/from/CC, attachments, template choices, marketing opt-out and operational notification rules. Evaluate current per-staff SMTP sender credentials and sender authorization; don't copy raw mailbox passwords into the new application tables as a transport design.

SMTP cannot guarantee exactly-once delivery across an uncertain acceptance/crash boundary. Use provider idempotency where actually supported; otherwise stable message correlation and explicit unknown-outcome reconciliation. Do not blindly retry an ambiguously accepted contract/invitation or claim that a database lease removes all duplicate-send risk.

## Historical import and cutover

Import **all** historical mail, removed rows, bodies, recipients, CC/sender metadata, failures/counters, desired/queued/sent/open timestamps, mass-message links and attachments. Preserve zero/sentinel raw values and record their typed interpretation. Search/history/report services expose that information in the new application; retaining an inaccessible dump alone is insufficient.

Do not automatically enqueue every imported row with a zero sent date. Map it to `legacy_held`, `historical_sent`, `historical_failed` or `historical_removed`, with source state retained. Review the outstanding set at cutover by business relevance, age, duplicate evidence, existing delivery/provider logs and links/attachments. Reactivate only current actionable work with an auditable carryover decision. Historical failures remain visible even when they will never be resent.

Stop legacy standard/direct/mass senders at the final write freeze and confirm one authoritative sender. Synchronize the database/file boundary, reconcile in-flight/unknown outcomes, import approved current work, then enable the new delivery worker. New environment defaults must prevent delivery during rehearsal. A general feature flag alone is insufficient if an immediate-send path can bypass it.

Monitor oldest eligible age, class-specific depth, held/dead-letter counts, provider acceptance/delivery/bounce rates, retry causes, lease age and failures. Alerting must use an independent operational channel so a broken mail provider is not the only way operators learn that mail is broken.

Acceptance covers a large historical table with a small live queue, provider outage/recovery, invalid recipients, scheduled and immediate commands, disabled sending, CC/attachments, worker termination before/after acceptance, stale leases, concurrent workers, mass expansion restart, bulk-vs-transactional fairness and migration with zero unintended sends.

## Provider-independent delivery (user-confirmed 2026-11-16)

Business features submit a provider-neutral message to the application mail service/outbox. Templates, recipient selection, attachments, queue leases, retry/backoff, attempt history and deduplication belong to the application, outside delivery drivers. A configured `MailTransport` delivers an envelope and returns provider receipt IDs plus classified retryable/permanent/uncertain outcomes. Gmail is a replaceable compatibility driver; SendGrid is an intended alternative. Provider selection never changes campaign/vendor business code or templates. Persist provider and receipt on each attempt so queued work and delivery events remain traceable after switching. Normalize authenticated provider webhook events separately; accepted submission is not proof of delivery. Handle uncertain send outcomes explicitly rather than promise exactly-once delivery or blindly resend. No real provider sends are enabled during migration verification.
