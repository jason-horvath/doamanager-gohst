# Company/contact editing increment

## Relationship navigation and quick editing — 2026-11-17

Staff can browse Vendors, Agencies and Clients directly under Relationships, with All companies retained for cross-type searches. `/companies/vendors`, `/companies/agencies` and `/companies/clients` (and equivalent `/api/v1` routes) reuse the same directory service and canonical records. The route fixes type 3, 2 or 1 respectively, even if a query supplies a conflicting `type_id`. Search, status, independent deletion filters, pagination and clear-filter links stay within that directory. Clients represents existing advertiser records; legacy IDs/types are unchanged.

Company profiles show contact delivery details, titles and responsibilities, with Quick edit actions also available in the main contact list. A page-scoped side drawer loads an authorized templ fragment from `GET /contacts/{id}/quick-edit` and saves names, title, delivery email/phones and responsibility flags through the existing revision-protected `PATCH /api/v1/contacts/{id}` command. Addresses, rich-text notes, responsibility notes, company linkage, status, deletion and login access are omitted from that patch and remain unchanged. The full editor remains linked for address/notes, and normal edit links work without JavaScript.

Native dialog focus containment, Escape/Close, focus restoration, unsaved-change confirmation, load failure recovery, preserved invalid input and explicit refresh after a conflict keep the company/contact list in place. Successful saves refresh the displayed contact row without navigation. The drawer entry is approximately 2.2 KB gzipped and loads only on company profile/contact list pages; it does not load Tiptap.

Verification uses real source rows in the disposable CRM harness: scoped directory/API agreement, query override protection, search/clear/pagination, mobile layout, keyboard and dirty-close behavior, invalid email, no-op save, audited changes, unchanged omitted fields and concurrent edits. The working preview/source records are not changed by mutation tests.

Validation completed: `go test ./...`, `go test -race ./app/routes ./app/services`, application/view vet, TypeScript and Vite build passed. The disposable actual-source CRM/activity harness passed both race-enabled integration tests and all nine browser cases, including the quick editor and existing full editor. Desktop/mobile drawer screenshots were visually reviewed.

The refreshed full-data development preview passed all three read-only relationship/directory/profile browser cases; mutation coverage ran separately in the disposable target. Tests explicitly choose a contact with a resolvable company while preserving legacy orphaned contacts. The local Vite asset server was restarted after it stopped during the session; preview HTML and page-specific assets are available again.

Authorized next step: move company/contact profiles from read-only projections to canonical editable PostgreSQL entities seeded from real imported data. Staff UI and API use the same commands. This is profile/lifecycle editing, not full CRM, recipient-routing or vendor-account parity.

## Ownership and preservation

- Canonical company/contact tables own editable profile data, business status, independent soft deletion and revisions. Typed child address tables have real foreign keys; unresolved source company/state IDs remain separately retained.
- Seed all 9,998 company and 5,368 contact source rows, including deleted/inactive records. Preserve repeated emails, source IDs, original deletion markers, unknown deletion timestamps, raw source evidence and remaining unmapped business fields.
- Company/contact directories, inventory vendor names and campaign agency/advertiser/vendor names query the same canonical CRM data.
- Once seeded, a snapshot refresh may not overwrite canonical edits. New snapshots with identical source company/contact/state rows may advance other imported domains; changed source CRM requires a reviewed merge/reseed workflow and the import rolls back. A fresh cutover target can seed from its final source snapshot.
- Profile updates, soft delete and restore use expected revisions, transactions, authenticated administrator policy and audit before/after records. Deletion never changes business status or cascades to contact/history rows.
- No new login is created by editing contact data. Delivery emails are not login identities. Role grants, vendor memberships and responsibility/recipient rules remain separate milestones.
- Profile edits do not send mail, alter partners, modify original source snapshots or rewrite issued documents.

## Real-data verification

Reconcile all migrated profile values, addresses, company links and independent status/deletion flags against the actual imported snapshot. Use actual source rows copied into an isolated disposable PostgreSQL database for edit/conflict/delete/restore/audit tests, and verify UI/API and campaign/inventory name agreement. Keep private fixtures/credentials outside version control. Synthetic edge cases complement these real rows, especially duplicate email and missing-parent cases; they do not replace real-data reconciliation.

The source PHP/MySQL system remains unchanged. Unknown/invalid historical values can remain unchanged during unrelated edits; validation of newly changed values must not silently repair or destroy legacy data.

## Implemented surface

- Companies: edit name, delivery email(s), phone, primary address and internal notes.
- Contacts: edit names/title, delivery email, individual office/mobile/home/fax phones, address and internal notes. Company membership/reassignment, recipient responsibilities and account grants are not inferred from these edits.
- `GET /companies/{id}/edit`, `POST /companies/{id}/edit`, equivalent contact routes, and `PATCH /api/v1/{companies,contacts}/{id}`. JSON commands reject unknown fields and require the expected `revision`. Missing JSON fields remain unchanged; empty strings clear optional text. Null optional values mean omitted changes.
- `POST /{companies,contacts}/{id}/{delete,restore}` and equivalent `/api/v1` routes, each requiring revision and CSRF for session-authenticated requests. Deletion never changes business status or physically removes related records.
- `GET /{companies,contacts}/{id}/history` and equivalent API, bounded at 50 events/page. Audit records contain actor, time, revision, action and explicit profile before/after state. These are new-application events; historical PHP change logs remain another migration milestone.
- Stale edits return 409; invalid changes return 422 with field errors and retained input. Deleted records must be restored before profile edits. No-op updates do not create revisions or audit noise.
- All reads and writes remain administrator-only. New record creation, business-status transitions, remaining billing/settings fields, scoped recipient management, staff permissions and vendor onboarding remain open parity work.

## Verified real source reconciliation

[crm-reconciliation.json](evidence/crm-reconciliation.json) records zero differences across the migrated profile/address/status/deletion fields for all 9,998 companies and 5,368 contacts, including 19,996 company address rows and 5,368 contact addresses. It confirms all 509 repeated-email groups and 15 unresolved company links remain present, with zero invented legacy deletion timestamps. Billing addresses were preserved separately in this increment; the [following increment](rich-text-and-crm.md) now makes billing delivery/address and contact responsibility defaults editable. Raw snapshots retain all remaining source fields and original null/sentinel values.

The aggregate check is reproducible with [verify_crm_source.sql](../../../scripts/verify_crm_source.sql). It was captured before new-application edits; subsequent intentional changes should appear as differences and be explained by audit history rather than repaired from source.

## Repeatable real-data command/browser verification

```sh
npm run build
python3 scripts/verify_crm_real_data.py
```

The harness selects actual linked agency/vendor/contact/campaign/inventory rows from the immutable source snapshot, copies them unchanged into a private temporary fixture, creates a dedicated `doamanager_slice_test_*` database and staff test principal, then runs Go race-enabled command tests and a browser edit workflow. It exercises revision conflicts, concurrent updates, no-op handling, validation rollback, audit attribution, current/deleted queries, delete/restore without business-state changes, company/contact separation from authentication, UI/API agreement and live names in campaign/inventory views. It also imports a new compatible source snapshot without overwriting edits and proves source drift rolls back.

The mutation browser case is gated by `DOA_ALLOW_CRM_MUTATIONS=1`, set only by this disposable-target harness; ordinary preview browser checks only read real forms and verify existing values. The harness removes its database, server, source fixture, sessions and test credentials afterward. No business-profile edits were made in the main preview database for verification, and the original PHP/MySQL database was not changed.

## Next increment: rich text, billing and responsibilities

Render source campaign HTML through an allowlisted server sanitizer while keeping the original archive unchanged. Use a reusable Tiptap editor loaded only on editing pages, with semantic formatting, lists, links, tables and icon controls. Do not normalize untouched source HTML simply by opening/saving unrelated fields. Brief edits require their own canonical ownership, revisions and audit, with import drift protection.

Extend existing company revisions/audit to billing delivery details and the separately stored billing address. Normalize contact responsibility flags into catalog/assignment rows while retaining every original flag value, including ambiguous nonstandard values. Availability maps exactly from `availabilityContact=1`; production/contracts/billing/programmatic from their respective `=2`; POP editor defaults from `locationContact=2`. The distinct sparsely populated `popContact` stays separately preserved. Do not infer campaign overrides, team defaults, access grants or marketing consent from these assignments; those remain separate migration milestones.

The rich-text/billing/responsibility increment described above is now implemented; see [current behavior and verification](rich-text-and-crm.md). Campaign-specific/team recipient defaults and account access remain separate work.
