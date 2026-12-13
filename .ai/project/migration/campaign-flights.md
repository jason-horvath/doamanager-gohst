# Flights and creative workflow

Source: DOA checkout `/Users/jasonhorvath/LocalDev/DOA/doamanager`, revision `2cdee8a2b586e3f1faed377827068f11168cb7e0` (clean). Traced `summaryProposal_flights.php`, `edit_flightDates.php`, `edit_creative.php`, `edit_flightDateBillboard.php`, `edit_dynamicContent.php`, FlightDate/Creative/CreativeDimensions/BillboardPOP/DynamicContent/ConflictingAds classes, `core/Flights/{README.md,RateSyncService.php}`, Proposal creative/document queries and media coverage helpers.

## Business contract

- Dates, stored billing periods and billability are distinct. Preserve imported periods until dates change; the legacy monthly and inclusive 28-day algorithms require characterized fixtures. A read must never create the blank creative that legacy `getCreative()` creates implicitly.
- Creative metadata includes four installation milestones, notes, tagline, content group, runtime allocation and dynamic flag. Runtime editing was disabled in DOA's source; retain original values. Content groups belong to one flight. Keep every creative and assignment ID, including duplicate creative/board occurrences.
- `billboard_pop` is the assignment and financial fact, not `proposal_billboard_details`. Preserve its complete source row, independent row deletion, document/IO/processing/print/hold links, schedule, quantity, spots and prices. POP document links prevent removal. Editing flight dates does not rewrite assignment custom dates or issued documents.
- Assignment creation selects an exact active Media entry. Existing assignments can outlive selected Media. No cross-campaign creative, document, flight or Media references. Display availability/dimension issues for review. Do not silently drop duplicates or repair historical dates.
- Manual Match Media Rates is an atomic separate command. Only client period cost and vendor period cost change. Explicit Media reference must match active same-campaign/unit entry; otherwise exactly one active candidate is required. Null rates become zero; zero is copied; decimal strings never traverse floating point. Preserve every unrelated field and reject the whole request on any invalid selection.
- Creative files and sized variants are private, immutable versions. Replacing/removing a reference must retain bytes and audit history. All file access checks campaign ownership. Legacy private keys never authorize access.
- Dynamic source has zero rows, as do sized variants, conflicting-ad decisions and data connections in this source snapshot. Preserve the tables and implement explicit configuration commands; never fetch arbitrary URLs or execute provider connections during preview. Countdown previews are local; external content remains behind a replaceable adapter.
- Conflicts derive from overlapping flights for a selected board on another non-lost/non-cancelled campaign, with explicit per-board campaign-pair decisions. Fix the legacy global-pair duplicate check rather than copying it.
- Save changes and held integration intents in one transaction, with revision checks and immutable before/after history. No provider API, playlist or mail delivery is authorized by this migration. Issued/signed contracts, invoices and POP evidence stay immutable; their generation, signature and payment workflows remain separately tracked.

## Preservation and acceptance

The flight source is an independent full-table read-only export; it does not switch the base campaign/RFP snapshot. Retain source schema, counts, raw JSON and digest. Source drift requires review rather than overwriting canonical edits. Orphans/deleted records are retained and reconciliation must count them. This document defines the intended contract; the implementation ledger and verification evidence determine delivered scope.

## Delivered workflow and integration boundaries

Staff HTML and JSON routes use one `FlightService` and controller-owned route registration. Dates/billability and creative/group/variant/dynamic CRUD are revision checked; new forms have creation receipts. Assignments select an exact active Media occurrence, keep each saved assignment ID and expose all applicable quantity, spot, price, printing-reference and custom schedule controls. Period type applies to custom billing; calendar-month and four-week billing keep their campaign meaning. Source-invalid dates remain editable as original text so an unrelated metadata change does not silently repair or clear them.

The source JavaScript's **first creative charging rule** matters: only the first assignment of a board in a flight receives automatic Media prices. A rotation on another creative starts with zero period prices. Explicit client production/install overrides retain their source behavior. Match chosen/all rates is a separate command and intentionally applies only the two period-price fields to its chosen saved assignments. It resolves source rates once, validates the full request and updates/audits/enqueues held intents in a batch. A local race-enabled 5,000-assignment check completed in approximately 4.6 seconds; this is a development observation, not a production workload benchmark.

`/campaigns/{id}/flights/coverage` and its `/api/v1` equivalent preserve the source's unique target-day union, campaign-date fallback, assigned-flight coverage, selected-board availability fallback, gaps and vendor/market/vendor-market/board groups. Coverage uses canonical flight/assignment changes plus the reviewed campaign/Media/RFP snapshot. It is not an invoice or a sum of financial periods. Media-selection mutations and new vendor quote selection still belong to the separate Media workflow.

Creative storage is a consumer-owned `FlightFiles` port with a private local adapter. Completed blobs are published atomically under content hashes; database references and before/after audit retain every prior version. HTML and JSON check campaign/parent ownership. Source TIFF/ZIP/extensionless artwork downloads remain available through rooted paths, with active or unknown content forced to a download. New uploads allow PNG/JPEG/GIF/WebP/TIFF/PDF/ZIP up to 16 MB. File versions are discoverable from the flight, and complete native change history is paginated at `/flights/history`. Source private keys and disk paths are not returned as authorization or public URLs.

Dynamic configuration includes content type, countdown format/time, data-connection reference, URL, font, color, emphasis, alignment, overflow and exact area geometry. Local previews support positioning and countdowns using the source New York clock. Actual external URL/data-connection rendering is still a runtime-adapter gate, explicitly listed in the parity ledger. The current source contains no dynamic areas/connections. Vendor creative requests/delivery, printing/shipping, POP collection and issued contracts/accounting are separate required workflows; preserving their relationships here does not claim those workflows are already delivered.

## Development import and verification

Run migrations before using these commands. Export filenames must be new private paths, outside version control:

```sh
go run ./cmd/migrate run
go run ./cmd/legacy export-flights -out tmp/private-flight-source.ndjson
go run ./cmd/legacy import-flights -file tmp/private-flight-source.ndjson
go run ./cmd/legacy verify-flights
python3 scripts/verify_campaign_flights.py
```

The independent flight import never changes `legacy.current_snapshot`. Source schema, every complete raw row, counts and digest remain immutable. Reimporting the same digest is a no-op; changed source data requires a reviewed merge rather than overwriting canonical edits. `verify-flights` distinguishes deliberate imported-row revisions and native records from untouched source differences. Its orphan count means zero campaign ownership or a missing flight parent; other historical relationship anomalies remain in full payloads for subsequent review. The preview retains 4,054 such rows and all 4,362 duplicate assignment groups. No deletion timestamp is invented for imported deletion markers.

Verification uses the full thirteen-table source stream and a separate disposable PostgreSQL database. It compares every imported payload and deletion state, runs 1,812 period fixtures produced directly by the PHP class, and executes only the PHP coverage helpers against forced read-only MySQL queries for an independent coverage comparison. Tests exercise exact Media prices, second-creative charging, revision conflicts, atomic rollback, ambiguous fallback, ownership, historical POP protection, a 5,000-row batch, files, group/variant/dynamic configuration, history pagination and desktop/mobile forms. The harness deletes only its own random test database, credentials, server/session paths and upload directory. Existing preview/business data and source PHP files are never mutated by the tests.

Configure `ACTIVITY_ASSET_ROOT` with the read-only original document root and `FLIGHT_ASSET_ROOT` with private writable storage (development default `.local/flight-assets`). These paths are not public/Vite assets. Preserve both storage roots during builds and cleanup. Provider execution and production cutover remain held.


The connected staff [Production printing/shipping workflow](campaign-production.md) now consumes exact placement identities without modifying assignment quantities, financial payloads or issued contracts. It adds independent production plans, reviewed orders, private packets and split printer-status intake. Real provider/artwork delivery and automatic polling remain operating gates.
