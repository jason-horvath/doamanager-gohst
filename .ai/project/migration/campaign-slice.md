# Campaign workspace and full parity tracking

Implemented November 16, 2026. This is the next read-only business slice toward full replacement. It is not a declaration of complete campaign feature parity. Follow [scope](../scope.md), [UI patterns](../ui-patterns.md) and the [feature ledger](features.md).

The following documents describe the original browsing increment. Brief editing, activity, vendor/RFP workflows and campaign Notes have since been added; [implementation status](implementation-status.md) is the current handoff. The user now requires completion one business workflow at a time, beginning from the summary's full tab/action tree. [The summary checklist](evidence/campaign-summary-parity.csv) and [source reference map](evidence/campaign-source-trace.json) keep unfinished behavior explicit. Campaign Notes and Contacts are implemented and verified; Flights/creative assignment is the next campaign workflow.

## Available

- `/campaigns`: bounded search, business-status filter, agency/advertiser filter and independent current/deleted/all record filter. Status labels come from the source catalogs.
- `/campaigns/{id}`: campaign identity/version, agency/advertiser, product, owner/CSR, dates, recorded budget, approval/vendor-visibility flags, timing/targeting, creative contact and campaign brief.
- `/campaigns/{id}/flights`: source flight dates, exact stored periods, billable flag, deleted-record filter and date-quality indicators.
- `/campaigns/{id}/media`: selected, removed, soft-deleted and all media records, stable pagination, unit/vendor links and original numeric rate/commission/install/production fields. Duplicate unit associations are retained as distinct records.
- `/campaigns/{id}/exclusions`: source exclusion list, separate from removed media, including unresolved unit references.
- Equivalent `/api/v1/campaigns` routes call the same policy-aware services. Each workspace response reads metadata, counts and its selected subsection from one PostgreSQL repeatable-read snapshot with an explicit snapshot ID.

This slice remains administrator-only. No campaign editing, status transitions, bookings, notifications or partner writes run from these screens. Campaign monetary values are stored values represented as decimal strings, not reconstructed invoice/flight/campaign totals. There is no new global browser JavaScript entry for these pages; disclosures and tabs use native HTML and ordinary links.

## Soft deletion is separate from business state

User-confirmed: `rowStatus` is soft deletion; `status` is the entity's business state. The UI/API now offers independent deletion and business filters. Source `rowStatus=1` is current, other source values remain marked soft-deleted. Both values are retained exactly in private source evidence.

A won campaign can have an open/completed/cancelled job state. A cancelled campaign can remain a current record. A removed selection (`proposal_billboard.status=2`) is not necessarily deleted. These distinctions are tested with separate fixtures. Directory filters also now separate inactive business status from deleted records; `status=all` means all business statuses within the chosen `record_state`.

Final normalized tables must model deletion independently. Existing data without deletion timestamps retains a legacy deletion marker/provenance; import time is not a deletion date. Delete/restore commands and audit requirements remain further work.

## Expanded snapshot

Version 2 adds nine complete tables to the original six-table snapshot. All fifteen tables are exported in one read-only InnoDB consistent transaction and activated atomically with their typed PostgreSQL projections. The new snapshot is additive history; the original snapshot remains retained.

| Additional table | Exact source rows retained |
| --- | ---: |
| `proposal` | 29,668 |
| `flight_date` | 35,473 |
| `proposal_billboard` | 1,383,118 |
| `proposal_billboard_details` | 0 |
| `proposal_billboard_blacklist` | 157,152 |
| `lu_proposalstatus` | 7 |
| `lu_jobstatus` | 3 |
| `products` | 1 |
| `users` | 60 |

Legacy users are private source evidence and a name-only staff-owner projection. They do not become new authenticating accounts. Source credentials/keys are not served by campaign APIs. The existing development administrator remains the only new staff account.

The source MySQL container was stopped again after export. IDON and legacy web/mail/cron/partner/AI services were not started. No production source or GCS file bytes were accessed or changed in this slice.

The importer still accepts the original six-table version-1 profile on a fresh target. It rejects an older or narrower new snapshot replacing the active newer snapshot. Re-importing an already known digest does not activate an old snapshot. Unknown primary-key shapes and unsupported profiles fail rather than dropping rows silently; version 2 explicitly supports legacy `users.user_id`.

```sh
go run ./cmd/migrate run
go run ./cmd/legacy export -out tmp/doa-campaign-snapshot.ndjson
go run ./cmd/legacy import -file tmp/doa-campaign-snapshot.ndjson
```

These are development commands, not a full production cutover tool. Complete database/file coverage, resumable transport, final deltas and canonical writable entities remain planned.

## Pricing/schema finding requiring characterization

The inspected local `proposal_billboard_details` table has zero rows and lacks many flight/pricing fields referenced by current PHP code. The shared PHP trait itself notes code copied from another product that was not fully adapted. The local `availability` table has 7,736,005 rows and is not imported by this profile.

Preserve this discrepancy as an open mapping issue. Do not populate missing financial facts with guessed values, infer flight totals from base selection rates, or declare an unfinished source branch authoritative merely because methods exist. Before financial edits/exports, characterize deployed data/code and existing billing formulas with representative business fixtures, then port shared calculations with explicit money/date/rounding rules. Original issued/signed artifacts remain immutable.

## Feature-level parity checkpoints

| ID | Capability | Current disposition / remaining acceptance |
| --- | --- | --- |
| CAM-01 | Campaign list/detail, stages and job state | Read UI/API implemented; creation, editing and transitions pending |
| CAM-02 | Flights, periods and billable state | Read implemented; edit, proration and financial calculation parity pending |
| CAM-03 | Selections, removal and duplicate associations | All source rows retained; read UI/API implemented; add/remove/reorder/commit commands pending |
| CAM-04 | Exclusions | Read UI/API implemented; write workflows pending |
| CAM-05 | RFPs, availability, drafts, vendor submissions | Core request/response workflow and complete local source history imported; see [RFP details](rfp-workflow.md). Email delivery, files/grid, selection, reconfirmation/holds and final parity remain open. |
| CAM-06 | Pricing, fees, commissions and profit | Original base values readable; shared calculations and financial reconciliation pending; schema issue above open |
| CAM-07 | Geography, maps, proximity and targeting | Brief/ZIP/county text readable; spatial services, map interactions and calculations pending |
| CAM-08 | Campaign contacts and recipient defaults | Pending responsibility/override mapping and recipient parity |
| CAM-09 | Holds, reconfirmation and reminders | Pending workflow/state/concurrency tests |
| CAM-10 | Contracts, IOs, amendments and signatures | Pending records/artifacts, authorized workflow and immutable issued-version parity |
| CAM-11 | Billing, invoices and QuickBooks | Pending financial, numbering/export and integration reconciliation |
| CAM-12 | Creative, printing and production logistics | Pending full field, scheduling, uploads and provider workflow parity |
| CAM-13 | POP, evidence, approvals and image version history | Pending records, file migration, history/restore and notification parity |
| CAM-14 | Spreadsheet layouts, Grid Wizard, PDFs and downloads | Pending configurable layout/formula/output parity and historical artifact access |
| CAM-15 | AI planner, reporting, intake and image tools | Pending full service/provider/workflow parity; see AI plans |
| CAM-16 | Notes, activity, calendar, change log and email history | Pending complete historical import and authorized screens |
| CAM-17 | Campaign clone/revision/marketing modes | Source identity/version/type values retained; business commands and exceptional modes pending |
| CAM-18 | Soft delete/restore, permissions and audit | Read separation implemented; explicit canonical commands, granular staff roles and audit pending |
| CAM-19 | Legacy APIs, links, callbacks and integrations | New read routes implemented; compatibility/partner contracts remain open |

The [column ledger](evidence/legacy-field-parity.csv) inventories 3,713 discovered fields across DOA application/geography objects. It distinguishes immutable raw preservation, typed read projections, pending business mapping, soft deletion and credential/alias fields. Raw preservation and a typed read projection do not mean write/calculation/UI parity is complete. Existing source/API/navigation inventories remain open until behavior tests and target dispositions resolve them.

## Verification

Disposable PostgreSQL fixtures check business/deletion separation, original zero and reversed dates, exact decimal rates/periods, orphan and duplicate selections, cross-campaign isolation, private credential exclusion, failed-import rollback and concurrent import serialization. Browser coverage checks campaign search/status filters, representative won campaign overview, flights, media/pricing disclosure, removal history, exclusions, API scoping, mobile overflow and logout denial. Full Go tests, race checks, build and development/production browser checks are tracked in implementation status.

The following [rich-text increment](rich-text-and-crm.md) now renders source HTML and adds canonical brief editing/revisions/audit with import ownership protection. Earlier descriptions of the entire workspace as read-only apply to the original slice; flights, media, targeting identifiers, pricing and lifecycle remain read-only. Embedded legacy images await authorized asset mapping.

The next [market/context increment](campaign-markets.md) adds requested/selected market coverage and more summary settings. Its [subfeature ledger](evidence/campaign-summary-parity.csv) traces the original summary and AJAX files/actions; incomplete exports, account access and feed/history remain explicit.
