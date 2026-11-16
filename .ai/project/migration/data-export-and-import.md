# Full legacy export and repeatable import

Hard requirement: launch with the existing business data and files, including historical/inactive records. An empty PostgreSQL database with newly built screens is not the replacement. Normalization must not erase the business history that makes current workflows usable.

## Export package

Create a protected, versioned migration package for each installation, with coordinated manifests and extraction boundary:

1. Full MySQL schema and data snapshot of **every business source table**, all statuses, plus view definitions, constraints/indexes, schema/migration metadata and required geography/site-router data. Preserve a raw recoverable source backup even when the target uses a normalized representation.
2. Machine-readable chunked table extracts for the importer, including table/column types, row counts, source identifiers, null/sentinel/encoding rules, batch IDs and checksums. Do not rely exclusively on executable SQL strings for data transformation.
3. Filesystem/bucket manifests and the original/version bytes from [the asset workstream](assets-and-gcp.md), linked to the same database snapshot and final-delta boundary.
4. A protected configuration/mapping inventory: installation settings, feature state, identity/provider/external-ID maps, schedules, source versions and importer/schema versions. Secrets and old credential material stay in a restricted backup/secret workflow, never in ordinary repository fixtures or public reports.
5. Exception and reconciliation reports: every source row and reference accounted for, including malformed/ambiguous/unknown rows; no `WHERE rowStatus=1` or "recent only" export filter.

The current local source includes separate DOA/IDON application schemas, geography schemas, and installation router rows. Source-only newer modules and a leftover test database need explicit classification; do not accidentally import test fixtures as business data or omit a real production schema because it was not present locally.

Use a consistent InnoDB snapshot for the initial export, with DDL changes controlled and relevant source metadata recorded. A MySQL dump can preserve the source schema/data; it is not a PostgreSQL schema migration. Bulk size, available disk, encryption/access, transfer location, extraction duration and production load need measurement before running a full production export. This planning pass did not create a multi-gigabyte source backup.

Multiple databases/servers and filesystem/object changes do not automatically share one snapshot. Record each source boundary and use the final controlled freeze/reconciliation to obtain a coherent release set. If downtime needs to be very short, design CDC/binlog capture and file deltas first; tables without primary keys or update timestamps require special handling.

## Importer contract

Implement a Go `cmd/importlegacy` with an explicit installation, source package, target environment/schema version and import batch. It must refuse an unrelated/production target unless invoked through the eventual controlled migration runbook. It never sends email, publishes partner feeds, triggers AI calls, or performs business automation merely because it imported old rows.

Load raw values into private staging; transform with versioned mapping rules; bulk-load normalized entities in dependency order; build/validate constraints/indexes; import assets and historical aliases; rebuild derived reporting views; then reconcile. Use COPY/batches, checkpoints and deterministic source keys. A dry-run/profile mode reports transformations/exceptions without writing business target tables.

Retain `(installation, source table, source primary key or stable import identity)` and import provenance. For no-primary-key source relations, define stable extraction identities/multiset comparison rather than assuming row order. Preserve many-to-one/one-to-many mapping explicitly when contacts, layouts or targeting are normalized. Rerunning a batch must not duplicate entities, history, documents, memberships or jobs.

Each source field has a disposition: direct mapping, normalized relation, immutable historical snapshot, transformed typed value with raw preservation, rebuilt projection with retained source evidence, or protected legacy archive **with an application access plan when business history is needed**. The default is preservation. No source data deletion, pruning of old queue rows, historical campaign filtering or cache/table dropping is part of migration by inference.

Malformed or orphaned records go to a retained exception store with enough provenance to resolve them; they are not silently skipped. Critical business/history exceptions block launch. A zero date may become an explicit unknown date, but its original value and decision must remain traceable. Conflicting financial records cannot be "fixed" by choosing the latest row without review.

Keep historical identity/recipient/owner/signature context even if accounts/companies are merged or revoked. Preserve all historical emails and their attachment references, but separate them from dispatchable jobs as specified in [email delivery](email-delivery.md). Preserve original signed/issued files rather than reconstructing them from current mutable records.

## Required reconciliation

| Layer | Verification |
| --- | --- |
| Source completeness | All business schemas/tables/columns/status groups represented; package manifests/checksums/counts and source boundary recorded |
| Row accounting | Each source row maps to target records or a visible retained exception/archive disposition; aggregate equality alone cannot hide dropped rows |
| Relationships | Parent/child/recipient/document links, historical records, provider IDs, grants and source-ID mappings resolve correctly |
| Business values | Campaign/flight/vendor/client prices, fees, taxes, billing/export totals, statuses and dates agree under documented corrections |
| Identity | Unique account mapping, verified memberships, original contacts/responsibilities/defaults/history; no accidental cross-company activation |
| Layouts and exports | Every layout/field/heading/assignment maps; formulas, demographic expansion and saved workbook templates verify |
| Files | Required original/version bytes exist at intended object generations, checksums/size match, access/link mapping works |
| Mail/automation | Historical and current work separated; zero unintended sends/publications; approved outstanding work reconciled |
| Usability | Old campaigns, documents, email history and business reports can actually be retrieved in the replacement UI/API |
| Repeatability/recovery | Same package produces deterministic reconciliation; interrupted import resumes safely; source and target restores rehearsed |

Deliver a signed-off per-installation reconciliation report and an unresolved-exception ledger before production cutover. File volume and database size make at least one timed full rehearsal necessary. Data migration, asset migration, feature parity and operational recovery are all mandatory gates.
