# Audit evidence

Collected November 16, 2026 from the local legacy working tree and Docker MySQL snapshots. This directory contains source/metadata inventories and aggregate results, not a production export, credentials, contact records, message bodies, private keys or password hashes.

| File | Meaning |
| --- | --- |
| [legacy-source-inventory.csv](legacy-source-inventory.csv) | 1,623 candidate executable PHP/JS/SQL sources, with area/line count and empty target/parity fields to populate |
| [legacy-api-inventory.csv](legacy-api-inventory.csv) | 180 discovered literal/constant-expanded API operations and conditional branches, source locations, contract verification and target-route fields |
| [legacy-navigation-inventory.csv](legacy-navigation-inventory.csv) | 177 staff-menu/portal entries, including duplicate menu references and the missing portal target |
| [legacy-database-inventory.csv](legacy-database-inventory.csv) | 475 application/geography/site-router tables/views across the two installations; approximate rows/allocation, columns/keys/index counts and mapping status |
| [legacy-schema-differences.csv](legacy-schema-differences.csv) | 74 column presence/type/nullability differences in shared application table names; not a full schema diff |
| [database-check-results.json](database-check-results.json) | Exact aggregate checks for core/identity/document/mail data and relevant limitations |
| [read-only-profile.sql](read-only-profile.sql) | Representative repeatable aggregate SQL, to run with a MySQL client explicitly connected to one source application schema |

Source inventory exclusions: `.git`, `vendor`, `node_modules`, `bower_components`, scratch/output/upload trees (`tmp`, `dtmp`, `Temp`, `download`, `downloads`, `documents`, `ContractDocuments`, image/font directories), bundled `PHPExcel`, `phppowerpoint`, `pdf`, historical `ai-context`, built `dist`, and nested `doaravel`. Included extensions are PHP, JS, TS and SQL. Some candidate files are bundled libraries or old implementations; classification is deliberately unverified. Python signal sources were separately inspected and documented in [AI analysis](../ai-and-ui.md).

Navigation extraction captures literal menu URLs, literal portal mappings, and the conditional home mapping. It is not an execution trace. API extraction excludes PHPDoc examples, expands `PlayLogs\Api::READ/WRITE` and both UniLED/neutral partner `READ` registrations, adds credential-admin routes and known direct conditional branches. Dynamic root/portal actions, standalone scripts, callbacks and external deployments still need behavior tracing.

Database inventory includes `doa_manager`/`doa_idon_manager`, each `doa_map_data`, and `site_router`; a leftover local Play Logs test schema is excluded. Application data/constraint counts are scoped to the application schema. All inspected base tables are InnoDB. Metadata `TABLE_ROWS` is an estimate; use aggregate count results when an exact count is stated.

Queries used `SET SESSION TRANSACTION READ ONLY`, `START TRANSACTION READ ONLY`, a 10–15 second `MAX_EXECUTION_TIME` limit and `ROLLBACK`. No source DML/DDL, sending, external API calls or file transfer occurred. The two source database containers were started for inspection; other application/sending containers remained stopped.

The simplified queue/campaign `EXPLAIN` results were used as limited diagnostics and are not latency benchmarks. A DOA email-body aggregate hit its 15-second cap; no result is implied for that check. Database aggregates were collected in separate read-only transactions over stopped-application local snapshots, not one production-wide backup transaction.

CSV statuses such as `requires_behavior_trace`, `unverified`, `requires_mapping` and blank targets are intentional evidence of remaining work. They must be resolved with target ownership and acceptance evidence before any claim of complete parity or production readiness.
