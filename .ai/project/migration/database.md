# Database analysis and PostgreSQL redesign

Audit: November 16, 2026, read-only local Docker snapshots. Proposed target entities below are design candidates, not an approved physical schema or executed migration.

User-confirmed semantics: `rowStatus` is soft deletion; `status` is a separate business state. Preserve both independently. Unknown deletion dates need source-marker provenance rather than an invented import-time timestamp. See the [column-level ledger](evidence/legacy-field-parity.csv) for discovered fields and open mappings.

## Measured baseline

| Observation | DOA (`doa_manager`) | IDON (`doa_idon_manager`) |
| --- | ---: | ---: |
| Base tables / views | 245 / 34 | 165 / 10 |
| Tables with primary keys | 233 | 156 |
| Declared foreign-key constraints | 6 | 4 |
| Declared unique constraints | 50 | 10 |
| Approximate allocated application data + indexes | 10,660 MiB | 113 MiB |
| Exact campaign/inventory associations | 1,383,118 | 2,885 |
| Active-row associations with missing proposal | 172 | 3 |
| Active-row associations with missing billboard | 3,973 | 3 |
| Repeated `(proposalId,billboardId)` groups with `rowStatus=1` | 1,821 groups / 5,579 excess rows | 1 group / 2 excess rows |
| Proposal zero start / end dates | 240 / 243 | 23 / 24 |
| Proposal end before start | 71 | 2 |
| Flight end before start | 55 | 2 |
| Inventory `(0,0)` coordinate pairs | 65 | 10 |
| Inventory coordinates outside latitude/longitude bounds | 2 | 0 |
| Repeated active campaign layout groups | 0 | 6 groups / 6 excess rows |

Missing-parent categories can overlap. Repeated association groups use `rowStatus=1` without restricting the separate business `status`; investigate whether they represent legitimate multiple selections/history/slots before defining a unique key. Reversed-date counts can overlap zero-date cases. These are repair candidates, not permission to delete data or replace dates automatically.

All inspected base tables use InnoDB. No database triggers, routines, or scheduled events were found in either application schema. That does not account for external cron, views, handwritten SQL, or implicit rules in PHP.

DOA's 12 tables without primary keys include `proposal_contact`, `company_default_contact`, several map relation tables, `sequence_table`, and backup/older tables. IDON has nine without primary keys. Import and change-capture strategies must account for these tables explicitly.

IDON's 175 application objects are a name subset of DOA's 279, but the shared tables have 74 column presence/type/nullability differences. This comparison intentionally excludes defaults, indexes, collations, view bodies, and row contents, so it is not a complete schema diff. Catalog rows also differ: 161 vs 137 spreadsheet field definitions. Use independent mappings and reconciliation; do not run DOA migrations blindly over IDON's MySQL copy.

## Storage and query findings

Approximate MySQL allocated sizes are metadata estimates, not exact row or live-content sizes:

- `email_queue`: 5,756 MiB; exact DOA row count 638,086. A read-only aggregate scanning message bodies exceeded the 15-second cap and was stopped by MySQL. That is evidence the scan is expensive locally, not proof the normal delivery query times out or that all records are pending.
- `availability`: 2,064 MiB, estimated 7.5 million rows; `proposal_billboard`: 543 MiB; `location`: 389 MiB; real-time availability and history: roughly 333/271 MiB.
- DOA geography `geo_area`: roughly 1,909 MiB. Do not duplicate large boundary JSON blobs into every campaign or UI result.
- Identical indexed column sequences exist on `billboard(state)` (`state`, `idx_billboard_state`) and `proposal_billboard(proposalId,billboardId,rowStatus,status)` (`idx_proposal_billboard_company`, `idx_proposal_billboard_status`). Verify full definitions and workload before removal; do not port both automatically.
- A sample campaign-selection `EXPLAIN` used a compound association index and primary-key join but required a temporary/filesort step for joined market/unit ordering. This was one estimated plan with a sample ID, not a representative performance benchmark.

Partition only when measured retention/query volume justifies it, particularly events/playback/history. Begin with correct predicates, relational keys, bounded queries, and useful indexes. Historic email bodies and evidence may need archive policies, but retention is a business decision; no automatic cleanup is proposed from size alone.

## Model the actual facts

| Area | Proposed entities / relationships | Migration intent |
| --- | --- | --- |
| Application | Explicit DOA deployment configuration and environment-separated database/storage | One DOA application; no IDON import, host-based pool selection or tenant framework |
| Organizations and identity | `accounts`, account emails/credentials; company contacts, account-company memberships, membership roles, contact responsibilities, recipient defaults, invitations/recovery tokens | Separate authentication from CRM contacts; preserve multi-company relationships and notification routing; see [identity plan](identity.md) |
| Companies | Companies with explicit kinds, addresses/billing profiles, associations, teams/plants/memberships | Preserve parent/corporate/agency/vendor distinctions and scoped settings |
| Inventory | Units/faces, vendor ownership history, external references, specifications, market/location, rate history, images/assets/spec sheets | Preserve physical identity and history across owner changes; no new cloned-unit identity for a routine transfer |
| Campaign | Campaigns, revisions, targeting/ZIP/county/location-list relations, flights | Split scalar fields from repeated targeting; preserve original IDs through mappings |
| Commercial selection | Campaign units, selection history, scoped vendor quote/response versions, flight-unit schedules, holds, pricing components | Distinguish a quote from a selection, actual booking, production instruction, or observed play |
| Contracts and IOs | Versioned documents, line items, approval/signature events, immutable commercial/address snapshots | Editing vendor master data must not rewrite a signed agreement |
| Documents | Assets and immutable versions, typed resource links, export artifacts, grants | Replace unvalidated paths/polymorphic table-number lookups with authorized links where practical; preserve historical references |
| Export configuration | Field definitions, layouts, layout versions, ordered columns, assignment/overrides, workbook mapping templates | Unpivot the wide layout table; preserve fallback behavior explicitly |
| Operations | Creative versions, production instructions, shipments, placement/POP requirements/submissions/evidence, playback batches/normalized observations | Preserve evidence and approval provenance; do not equate intended scheduling with actual playback |
| Integration | Partner identities, external ID mappings, inbound events, sync runs, delivery/outbox, idempotency | Provider IDs unique in their provider/account/resource scope; retained source payloads and replay history |
| Activity/jobs | Audit/domain events, user activity sessions/summaries, jobs/leases/attempts, notification preferences | One job model with domain-specific payload/result schemas and auditable effects |
| AI | Planning parameters/runs/steps, candidate feature snapshots, decisions/feedback, provider/model versions, attachments/cache | Preserve reproducibility; model scores never become independent campaign truth |

This is not a requirement to maximize table count. Normalize relationships/constraints where they prevent ambiguity. Keep intentional immutable snapshots for signed contracts, quotes, exports, audits, and historical rate decisions. Snapshot duplication has a different purpose from conflicting mutable copies.

## Use PostgreSQL deliberately

1. **Relational integrity:** primary keys and scoped foreign keys, with explicit delete behavior. Default historical/commercial references to restrict, not cascade. Index foreign-key columns used by real queries; PostgreSQL does not create those indexes automatically.
2. **Domain constraints:** `NOT NULL` only where the domain guarantees a value, checks for valid dates/coordinates/counts, explicit status/state transitions and allowed units. Convert unknown/sentinel values with recorded rules. Negative credit/adjustment amounts may be legitimate; do not impose blanket nonnegative money constraints.
3. **Time and money:** use `date` for campaign/flight dates, `timestamptz` for instants and an IANA zone where local scheduling matters. Keep explicit decimal money/rates/percentages with currency and rounding policy; no float arithmetic in finance. Most inspected legacy amounts already use decimal; the redesign must preserve that advantage. `company.oohSoftwareFeePercent` is a measured float exception; `proposal.oohBudget` is text needing parsing/exception handling.
4. **Spatial search:** indexed PostGIS `geography(Point,4326)` for real distances and `geometry(MultiPolygon,4326)` for boundaries where suitable. `ST_DWithin` on geography uses meters and can use spatial indexes. Preserve miles as a UI unit via conversion. Validate coordinate ranges, SRIDs and missing-location semantics. [PostGIS reference](https://postgis.net/docs/ST_DWithin.html).
5. **Booking intervals:** model flight/hold periods with clear inclusive end-date rules; `daterange` is a candidate for overlap queries. A half-open representation can convert an inclusive source end into the next date. Use an exclusion constraint only for genuinely exclusive slots/resources. Digital inventory can allow several advertisers/spots, requiring a capacity-aware serialized allocation, not a blanket no-overlap constraint. [PostgreSQL range constraints](https://www.postgresql.org/docs/current/rangetypes.html).
6. **Partial indexes:** targeted indexes for active selections, pending jobs and unsent outbox work can avoid indexing the full historical set. A unique active key is only valid after business-key decisions and duplicate classification. [Partial index reference](https://www.postgresql.org/docs/current/indexes-partial.html).
7. **JSONB at the boundary:** use versioned JSONB for provider payloads, flexible audit metadata and mapping options; query frequently used fields relationally. Invalid JSON/text needs an exception path; do not cast blindly. Preserve raw signed/request bytes separately when exact byte order/format matters because JSONB changes representation. [JSON type reference](https://www.postgresql.org/docs/current/datatype-json.html).
8. **Search/reporting:** evaluate `tsvector`/GIN for descriptive full-text and `pg_trgm` for actual substring/fuzzy workloads. Avoid a universal GIN index on every JSON field. Use materialized summaries only with freshness and rebuild contracts; finance remains traceable to authoritative facts.
9. **Concurrency:** transactional unique claims, `FOR UPDATE SKIP LOCKED` for job queues, leases, optimistic versions for drafts and edits, and row/capacity locking for final booking/contract operations. Define retry behavior for serialization/conflict errors; retries must not duplicate external effects.

PostGIS should replace slow/manual spatial evaluation where semantics match. pgvector is optional: do not migrate Qdrant or embeddings simply because PostgreSQL offers an extension. Inventory deployed vector collections and retrieval behavior first.

## Conversion hazards to handle explicitly

- MySQL permissive dates/coercions, numeric text/empty strings and `0` foreign-key sentinels do not translate directly to typed PostgreSQL columns.
- Boolean fields often use 0/1/2/null as distinct historical conventions; contact responsibilities especially cannot be converted with a generic truthiness cast.
- Legacy PHP serialized fields, comma lists, `GROUP_CONCAT`-encoded structures, mixed JSON/text, and polymorphic document/note links need dedicated parsers/mappings.
- Case/accent behavior changes affect email, company names and search. Define identity normalization independently of display values; do not apply email uniqueness to all CRM contact rows.
- Mixed-case identifiers such as `vendorResponse`, `proposalCustomFields`, and paired case-variant billing views need an explicit snake_case map. Recreate view logic in PostgreSQL; a dump translator is insufficient.
- Replace MySQL-specific `FIELD`, date functions, `IF`, `GROUP_CONCAT`, backticks, `INSERT IGNORE` and implicit group-by behavior with explicit PostgreSQL queries.
- Preserve existing ID/provider/public-link references using `(source_installation, source_table, source_id) → target_id` mappings. Never assume an ID from IDON identifies the same entity in DOA.
- SQL dump files in `ai-context/` are additional historical evidence, not the current source of schema truth. Installed migrations and live local metadata already differ.

## Migration procedure

1. Catalog every source table/view and field. Fill the inventory disposition: normalized mapping, reference data, retained history/archive, or rebuilt projection/view with source preservation. Separately identify non-business test databases. Preserve all existing business data, including inactive/old rows; do not infer permission to discard caches, backup tables or historical records from their names. Add a column-level transform ledger before import code.
2. Take consistent extracts from each installation and the required geography/site-routing sources. Preserve protected raw snapshots outside source control with manifest, source timestamp, checksums, schema version and access controls. Do not put production rows, credentials, hashes, or tokens in this repository.
3. Load raw values into isolated staging tables without losing malformed values. Use stable identity/mapping keys. Keep all rejected/orphan/ambiguous rows in a private exception ledger, with counts exposed to operators.
4. Transform/load in dependency order: reference data/organizations/identity → inventory/locations → campaigns/flights → quotes/selections → contracts/operations/evidence → billing/integrations/history. COPY/batch-load large relations; do not run a per-row HTTP migration.
5. Reconcile identity/memberships and each duplicate class. Preserve financial/document provenance and source IDs. Re-run deterministically; use import-batch IDs and explicit upsert keys so retries do not duplicate history.
6. Build/validate constraints and selected indexes after bulk loading where appropriate. Check sequences after preserving numeric IDs. Rebuild PostgreSQL views/report projections with verified semantics.
7. Reconcile counts by business scope/status, orphan/exception counts, pricing totals per campaign/flight/vendor, external IDs, all saved layouts/columns, and asset byte checksums. Equal total row counts alone are insufficient after normalization.
8. Rehearse asset migration: local paths, GCS/S3 pointers, versions, signed contracts, filenames and relative URLs. Re-fetch only through authorized source mechanisms; do not expose object paths as authorization.
9. Run dual read comparisons and synthetic workflow tests without external delivery. Time the final extract/load/reconciliation and backup restore. Then use the launch/rollback procedure in [the plan](plan.md).

## Open data decisions

Resolve with business owners: ambiguous duplicate selections; missing parent references; original vs corrected dates; unknown coordinates; retain/archive horizons; canonical unit identity after transfers; billing/proration/rounding edge cases; layout fallback precedence; contact responsibility/default-recipient semantics; and which older views/reports are active. Do not silently resolve these by copying whichever row MySQL returns first.

The full source export/import and row-accounting contract is defined in [data export/import](data-export-and-import.md). Historical data remains retrievable in the replacement application. Mail history is preserved in full but is not automatically eligible for dispatch; see [email delivery](email-delivery.md).

[Purchase/financial history and analytics](financial-history.md) is a mandatory acceptance contract. Preserve every legacy fact and file, stage foreign-key repairs with retained source IDs/exception records, reconcile exact historical values and label any corrected analytical definitions. Do not satisfy new constraints by discarding historical children or fabricating business parents.
