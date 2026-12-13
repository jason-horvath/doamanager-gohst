# First business slice: staff directories

Implemented November 16, 2026. Read [scope](../scope.md) and [staff UI conventions](../ui-patterns.md). The staff shell follows the user's supplied left-navigation/card reference. Vendors remain the only external human users; the current directory slice is restricted to active staff administrators.

## Available behavior

- `/dashboard`: actual active company/vendor/contact/inventory counts and links, with source snapshot time.
- `/companies`, `/contacts`, `/inventory`: searchable paginated lists, independent business-status and current/deleted/all record filters, stable ordering and detail routes using original numeric IDs.
- Company detail links to its contact records and inventory. Contacts preserve their company association; repeated emails remain separate business records.
- Inventory detail includes media type, owning company, market/CBSA, location, exact stored decimal coordinates and dimensions. Missing parent records remain visible as unavailable associations rather than being silently discarded.
- `/account`: staff account details; existing sign-in and logout remain available.
- `/api/v1/{companies,contacts,inventory}` and `/{id}` share directory services and policy with the UI. Query parameters include `q`, `status`, `company_id`, `state`, `type_id`, `record_state`, `page` and `page_size` where applicable. Page sizes are 25, 50 or 100; default page is 1. Types filter companies, state filters companies/inventory and company ID filters contacts/inventory.

This document describes the initial read slice. [Canonical CRM editing](crm-editing.md) now adds company/contact profile, deletion/restore and audit commands; inventory remains read-only. Recipient responsibilities, image/document access, maps, exports and vendor onboarding remain further milestones. No navigation item implies a completed feature that lacks a working route.

## Imported local snapshot

The first snapshot was captured at 2026-11-16 17:00 UTC from local DOA MySQL, using one read-only InnoDB consistent snapshot for all rows and table counts. IDON was not read or imported in this increment. The DOA MySQL container was returned to its original stopped state after export; legacy web/cron/mail processes were not started.

| Source table | Complete source rows retained |
| --- | ---: |
| `company` | 9,998 |
| `contacts` | 5,368 |
| `billboard` | 72,049 |
| `plu_states` | 51 |
| `lu_advertisingtype` | 32 |
| `lu_market` | 1,306 |

Counts include inactive and soft-deleted records. Overview active counts are 8,367 companies, 279 vendor companies, 4,271 contacts and 64,627 inventory records, using `status=1 AND rowStatus=1`. A vendor company count is not a count of vendor login accounts. Unknown status/type values are retained; detailed business status interpretation remains part of parity work.

This is a **partial migration snapshot**, not a full application migration. All source columns for these six tables are retained privately, including legacy auth/key fields; those fields are never used to create credentials or returned in directory DTOs. Existing staff accounts are independent and unaffected. This describes the original version-1 slice. The subsequent [campaign slice](campaign-slice.md) imports campaigns, flights and media history; mail history, layouts, document metadata and actual file bytes remain pending.

## Storage and import contract

- `legacy.snapshots` records source, capture/import time, schema metadata, exact counts and SHA-256 digest. `legacy.records` retains full raw JSONB by snapshot/table/original ID. The archive is sensitive and is not an HTTP surface.
- `readmodel.companies`, `readmodel.contacts` and `readmodel.inventory` retain typed indexed projections per snapshot. The initial `directory_*` views selected the active snapshot. The CRM increment now routes company/contact views to canonical `crm` tables; inventory still selects its active snapshot projection.
- Raw JSON is decoded once when building the projection. Screen queries use explicit columns, typed repositories, bound parameters, cancellation, stable ordering and indexed names/relationships. List count and rows share a repeatable-read transaction.
- Import uses PostgreSQL COPY in one transaction. Completion, table order, IDs, duplicate keys, exact counts and file digest are checked. Projection building, source evidence and the active pointer commit together; failure rolls everything back. Advisory locking serializes import activation. An identical file is recognized without duplicating rows or reactivating an old snapshot.
- New snapshots preserve previous evidence/projections. No partial import becomes active. There is no mid-file resume yet; safe rerun and idempotency exist. Full export coverage, resumable transfer, final delta handling and final normalized migration remain planned.
- Keep canonical business writes out of these snapshot projections. Company/contact editing now has its normalized schema, explicit ID mapping and guarded seed/import ownership; later snapshots cannot overwrite those edits. Inventory editing still requires a corresponding ownership/cutover design.

## Local commands

The source DOA MySQL container must already be available. These commands do not start the legacy web application or workers. Export uses Docker's existing container environment for MySQL credentials, without putting passwords in command arguments.

```sh
go run ./cmd/migrate run
go run ./cmd/legacy export -out tmp/doa-directory-snapshot.ndjson
go run ./cmd/legacy import -file tmp/doa-directory-snapshot.ndjson
```

Export requires a new output file and creates it with mode 0600; incomplete output is removed on failure. Use an ignored/private location such as `tmp/`. The export contains sensitive business and legacy credential data. Restore the source container's original running/stopped state after export. Import is restricted to `APP_ENV_KEY=development`; it is not a production cutover tool.

## Verification

Service/route tests cover filter bounds, literal search handling, active/revoked accounts, vendor denial, UI/API agreement, safe errors and missing records. The opt-in `TestSnapshotImportReconciliationAndDirectory` uses a separate disposable PostgreSQL database named `doamanager_slice_test_*` via `DOA_TEST_DATABASE_DSN`; it verifies idempotency, failed-import rollback, duplicate-email preservation, inactive/orphan retention, decimal precision, corrected CBSA joins and concurrent duplicate import serialization. It never targets the development business snapshot.

The authenticated Playwright case uses `DOA_BROWSER_STAFF_EMAIL` and `DOA_BROWSER_STAFF_PASSWORD` supplied in the process environment. It checks the 240px desktop sidebar, overview, company/contact/inventory details, API results, pagination without overlap, search page reset, disclosure navigation, mobile overflow, logout and denial afterward. Credentials and browser session state are not committed.

User-confirmed deletion semantics supersede the earlier archive terminology: `rowStatus` is soft deletion, independent from `status`. Current records are the default; inactive business states and soft-deleted records have separate filters. `status=all` does not include deleted records unless `record_state` selects them.
