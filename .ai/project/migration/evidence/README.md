# Audit evidence

Collected November 16, 2026 from the local legacy working tree and Docker MySQL snapshots. This directory contains source/metadata inventories and aggregate results, not a production export, credentials, contact records, message bodies, private keys or password hashes.

| File | Meaning |
| --- | --- |
| [crm-reconciliation.json](crm-reconciliation.json) | Aggregate reconciliation of the actual-source canonical CRM seed: profiles, addresses, status/deletion, duplicate emails and unresolved links |
| [legacy-source-inventory.csv](legacy-source-inventory.csv) | 1,623 candidate executable PHP/JS/SQL sources, with area/line count and empty target/parity fields to populate |
| [legacy-api-inventory.csv](legacy-api-inventory.csv) | 180 discovered literal/constant-expanded API operations and conditional branches, source locations, contract verification and target-route fields |
| [legacy-navigation-inventory.csv](legacy-navigation-inventory.csv) | 177 staff-menu/portal entries, including duplicate menu references and the missing portal target |
| [legacy-database-inventory.csv](legacy-database-inventory.csv) | 475 application/geography/site-router tables/views across the two installations; approximate rows/allocation, columns/keys/index counts and mapping status |
| [legacy-field-parity.csv](legacy-field-parity.csv) | 3,713 DOA application/geography source fields, raw-preservation/read-projection/open-mapping dispositions and explicit deletion/credential semantics |
| [legacy-schema-differences.csv](legacy-schema-differences.csv) | 74 column presence/type/nullability differences in shared application table names; not a full schema diff |
| [database-check-results.json](database-check-results.json) | Exact aggregate checks for core/identity/document/mail data and relevant limitations |
| [read-only-profile.sql](read-only-profile.sql) | Representative repeatable aggregate SQL, to run with a MySQL client explicitly connected to one source application schema |

Source inventory exclusions: `.git`, `vendor`, `node_modules`, `bower_components`, scratch/output/upload trees (`tmp`, `dtmp`, `Temp`, `download`, `downloads`, `documents`, `ContractDocuments`, image/font directories), bundled `PHPExcel`, `phppowerpoint`, `pdf`, historical `ai-context`, built `dist`, and nested `doaravel`. Included extensions are PHP, JS, TS and SQL. Some candidate files are bundled libraries or old implementations; classification is deliberately unverified. Python signal sources were separately inspected and documented in [AI analysis](../ai-and-ui.md).

Navigation extraction captures literal menu URLs, literal portal mappings, and the conditional home mapping. It is not an execution trace. API extraction excludes PHPDoc examples, expands `PlayLogs\Api::READ/WRITE` and both UniLED/neutral partner `READ` registrations, adds credential-admin routes and known direct conditional branches. Dynamic root/portal actions, standalone scripts, callbacks and external deployments still need behavior tracing.

Database inventory includes `doa_manager`/`doa_idon_manager`, each `doa_map_data`, and `site_router`; a leftover local Play Logs test schema is excluded. Application data/constraint counts are scoped to the application schema. All inspected base tables are InnoDB. Metadata `TABLE_ROWS` is an estimate; use aggregate count results when an exact count is stated.

Queries used `SET SESSION TRANSACTION READ ONLY`, `START TRANSACTION READ ONLY`, a 10–15 second `MAX_EXECUTION_TIME` limit and `ROLLBACK`. No source DML/DDL, sending, external API calls or file transfer occurred. The two source database containers were started for inspection; other application/sending containers remained stopped.

The simplified queue/campaign `EXPLAIN` results were used as limited diagnostics and are not latency benchmarks. A DOA email-body aggregate hit its 15-second cap; no result is implied for that check. Database aggregates were collected in separate read-only transactions over stopped-application local snapshots, not one production-wide backup transaction.

CSV statuses such as `requires_behavior_trace`, `unverified`, `requires_mapping` and blank targets are intentional evidence of remaining work. They must be resolved with target ownership and acceptance evidence before any claim of complete parity or production readiness.

- [rich-crm-reconciliation.json](rich-crm-reconciliation.json): aggregate-only source equality for billing delivery, responsibility source flags/defaults/notes, and original canonical campaign briefs. Captured before application edits; subsequent intentional edits belong in audit history.

- [campaign-market-reconciliation.json](campaign-market-reconciliation.json): aggregate equality for full market/location/context projections and screenshot campaign #28536.
- [campaign-summary-parity.csv](campaign-summary-parity.csv): source summary/AJAX/included-file features, target ownership and honest implemented/partial/pending dispositions.

- [activity-reconciliation.json](activity-reconciliation.json): read-only aggregate equality for all local events, notifications and personal preferences, with all recorded/configured event and entity kinds accounted for. See `scripts/verify_activity_source.sql`; no private event payloads are included.
- [activity-type-catalog.json](activity-type-catalog.json): configured legacy notification types plus new implemented edit types; observed source types are also discovered dynamically during import.

- [vendor-access-reconciliation.json](vendor-access-reconciliation.json): source-contact preservation, real duplicate-email vendor cohort counts, canonical login uniqueness and zero automatic membership/account grants. No personal addresses or credentials are included.

- [rfp-reconciliation.json](rfp-reconciliation.json): full profile-5 RFP table counts, zero differences in all projected availability fields, preserved non-current/deleted availability and zero automatic grants/submissions/delivery. No personal source rows, addresses or credentials are included.

- [campaign-source-trace.json](campaign-source-trace.json): literal reference inventory rooted in the campaign summary, with tab/domain/shared-JavaScript seeds and bounded dependency traversal. Working-file hashes distinguish the current source from the original audit revision. `scripts/trace_campaign_summary.py` can regenerate it. Comments, inactive branches and unresolved dynamic dispatch require classification; this does not establish behavioral parity.
- [campaign-notes-reconciliation.json](campaign-notes-reconciliation.json): complete independent note/ownership import, original note metadata and campaign-link equality, and explicit unresolved/shared-owner counts. Regenerate aggregates with `go run ./cmd/legacy verify-notes`. This stream does not replace or narrow the active campaign/RFP snapshot. No note content or personal identities are included.
- [campaign-source-review.json](campaign-source-review.json): repeat source revision/hash check and newly detailed review/reporting/mail-evidence requirements. An unchanged checkout does not establish that the earlier feature catalogue was exhaustive.
- [campaign-contacts-reconciliation.json](campaign-contacts-reconciliation.json): current-source profiles retained and independent eligibility/selection/default checks for the tested campaign, with scoped counts and isolated command/browser results. Run `python3 scripts/verify_campaign_contacts.py`; no personal rows or credentials are included. This real-source fixture is newer than the unchanged development base snapshot.


Flight evidence (2026-12-08): `campaign-flights-source.json` records the exact reviewed source hashes; `campaign-flights-reconciliation.json` is generated only after the complete disposable workflow/browser harness passes. It preserves all thirteen source tables, compares full canonical source payloads/deletion states, characterizes PHP billing periods and coverage, and tests a 5,000-assignment atomic rate batch. `campaign-flights-preview.json` records aggregate read-only preview reconciliation separately from native test mutations. Source data, raw filenames, credentials and business exports are kept out of these evidence files. See `../campaign-flights.md` for scope and remaining integration/commercial gates.

- [campaign-documents-source.json](campaign-documents-source.json), [campaign-documents-php.json](campaign-documents-php.json), [campaign-documents-preview.json](campaign-documents-preview.json) and [campaign-documents-reconciliation.json](campaign-documents-reconciliation.json): current PHP source fingerprints, original read-predicate results, complete 4-table metadata/ownership reconciliation and disposable staff/vendor workflow verification. Original file paths and payloads stay private; unavailable original assets are not fabricated or silently skipped.

- [vendor-notes-source.json](vendor-notes-source.json), [vendor-notes-preview.json](vendor-notes-preview.json), [vendor-notes-reconciliation.json](vendor-notes-reconciliation.json): source fingerprints and full note/author/date/body preservation, actual PHP staff selection comparison and connected RFP capture/privacy/correction verification. Unknown source authors are not inferred.

- `rfp-coverage-source.json`, `rfp-coverage-preview.json`, `rfp-coverage-reconciliation.json`: original PHP helper/file hashes, independent physical-board/source-map comparisons, queue cohort/full location index counts and policy/native/browser verification scope; email transport and full historical message migration remain separate.

Campaign PDF evidence: [source trace](campaign-pdf-source-trace.json) records the clean source revision/file hashes; [reconciliation](campaign-pdf-reconciliation.json) records resolved selection/order/identifiers and job/integrity verification in a disposable database. Private generated PDFs and screenshots stay in ignored `output/` and `tmp/`. See [workflow gates](../campaign-pdfs.md).

[Campaign PDF target reconciliation](campaign-pdf-target-reconciliation.json) independently compares source map proximity calculations for campaign 28536 against the main preview through read-only calls; no PDF jobs or business mutations are created.

- [campaign-media-reconciliation.json](campaign-media-reconciliation.json): aggregate real-source projection and race/command/browser verification for Media selection/pricing/exclusions and connected Flights/PDF behavior.
- [campaign-media-parity.csv](campaign-media-parity.csv): detailed business actions and evidence, including explicit pending connected tools.
- [campaign-media-source.json](campaign-media-source.json): clean source revision and traced business entrypoint fingerprints; no source records or credentials.

- [image-repair-reconciliation.json](image-repair-reconciliation.json): actual-source queue/PHP-condition, exact-byte/version, transaction/preview and production browser verification.
- [image-repair-parity.csv](image-repair-parity.csv): 31 scoped business actions, operational gates and separate POP work.
- [image-repair-source.json](image-repair-source.json): clean source revision, ten traced source fingerprints and independent original history scope.


Proposal Grid Wizard evidence: [source hashes/catalog/import counts](proposal-grid-source.json), [source/command reconciliation](campaign-grid-reconciliation.json), [browser workflow](proposal-grid-browser.json), [detailed parity map](proposal-grid-parity.csv) and [unchanged main preview state](proposal-grid-preview-state.json). The private 1.48-million-row enrichment archive and generated workbooks remain outside this evidence directory.

Record accountability: [verification and unchanged main business data](record-accountability-verification.json), with coverage and future-feature rules in [record-accountability.md](../record-accountability.md).

[Document library verification](document-library-verification.json) records native ownership/version/audit and existing campaign/vendor regressions, with [architecture and scope](../document-library.md).

December 12 billing increment: [campaign-billing-verification.json](campaign-billing-verification.json) records actual PHP/native cell comparisons, synthetic/native command tests, browser checks, bundle boundaries, source limitations and the before/after selected-Media query plan. Detailed source dispositions are in [campaign-billing.md](../campaign-billing.md).

Proposal campaign map: [campaign-map-verification.json](campaign-map-verification.json) records source/native board and purchase-count comparisons, query-plan timings and equivalence, disposable native-command/browser checks, lazy TypeScript bundles and explicit scope limits. [campaign-map-parity.csv](campaign-map-parity.csv) maps each implemented application action to the source and acceptance coverage. Source and full-scope limitations are documented in [campaign-map.md](../campaign-map.md).

`planner-geography-parity.csv` records the full geography/data increment and distinguishes completed native data/map operations from the pending Signal/Planner consumers. `planner-geography-verification.json` is regenerated by `scripts/verify_geography_source.py`: complete source/native table counts, full-resolution WKB reconciliation and sampled read-only original PHP neighbor/point comparisons. Private raw mapping archives, geometry dumps and mapping reference secrets stay outside this evidence directory.

`planner-workflow-parity.csv` distinguishes the implemented Signal/native core workflow and integration settings from remaining full-source discovery/context/training work. The local verification scripts exercise actual trained-model inference, frozen review/selection commands, masked configuration and source feature-vector comparison in disposable databases. The optional new Signal image build encountered Docker Hub metadata timeout; it did not affect the healthy shared Signal service used by the application.

[Planner review verification](planner-review-verification.json) records durable personal checks/filters, exact paginated run comparisons, concurrent-tab and lost-response recovery, transactional audit rollback, scoped access, lazy assets and main-preview isolation. Signal+Gemini comparison is implemented in the following increment; nearby comparison is implemented below and baseline comparison remains a separate gate.

[Planner engine/allocation verification](planner-engines-verification.json) records all four engines, actual local Signal inference, grounded Gemini HTTP fixtures and explicit fallback/failure evidence, same-run dual comparison/review/apply, exact allocation and demographic constraints, provider accountability, indexed audience sampling, map rings and isolated browser regressions. No paid Google call was made; live key/model delivery is a separate validation gate.

[Nearby Planner verification](planner-nearby-verification.json) records original pure audience-helper comparison, current/frozen audience separation, run/campaign/role boundaries, indexed geodesic query sampling, no-quote/context-only inventory, dateline/polar/limit cases, no-write assertions, lazy photo/map/dialog browser behavior and existing Planner/map regressions.

[Planner impact/coverage verification](planner-coverage-verification.json) records original PHP membership arithmetic, explicit duplicate/unknown corrections, frozen baseline metadata and stale-input guard, scoped primary/Gemini/personal-review analyses, market/drill-down metrics, all-page check presets/manual race protection, count-assisted automatic runs, reviewed Apply and isolated browser/regression checks.


[Planner discovery verification](planner-discovery-verification.json) records original reference aliases/prefixes, exact response/reference/context projections, whole-RFP versus board declines, current/frozen quote safety, scoped nearby access, full counts/pagination/fingerprints, early 20,000-board scope protection, lazy photo/map/browser regressions, imported-data query samples and the isolated native flag projection benchmark. This increment does not create theoretical availability, train models or claim full Planner parity.


[Planner explorer verification](planner-explorer-verification.json) records original UI control characterization, 2,000-card filter/facet/order/revision/access checks, complete-view and failed-page selection protection, persistence, mobile toolbar behavior, bounded local timing samples and existing Planner regressions. Theoretical quote generation and native training remain separate.


[Planner map workbench verification](planner-map-workbench-verification.json) records compact 2,000-card map reads, all-page matching IDs, actor/campaign/archive access, frozen versus retained context, saved display preferences, dateline/coincident coordinates, eligible viewport selection, exact duplicate-label card focus, lazy labels/popups, boundary/viewport preservation and shared map regressions. It distinguishes scalar projection size from browser wire/load guarantees and records the unchanged main preview.


[Purchase-history verification](purchase-history-verification.json) records original PHP count-SQL reconciliation against the imported source, corrected assignment-independent count semantics, exact source/native rates and dates, retained/unknown state handling, frozen/current context, bounded consistent pages, lazy connected UI, policy guards and existing Planner/Media/map regressions. Financial/payment and sibling-company history completeness are not claimed.


[Financial reconciliation verification](financial-reconciliation-verification.json) covers the independent complete five-table financial stream, explicit sibling scope, exact invoice/bill/payment/credit evidence, canonical originals, reviewed drafts, audited reversible exclusion, scoped live QuickBooks fixtures, replacement/failure/cancellation, current real-data query samples and connected UI regressions. It explicitly distinguishes fixture success from a real connected Intuit company and full accounting cutover.


[Billing-preparation verification](billing-preparation-verification.json) records original memo helper comparisons, inherited/custom template policy, full-set completeness, batched source evidence, explicit clear/restore/reset, atomic and concurrent saves, changed-input rejection, retained actor/business context, all-page copy, CSV, responsive production UI, existing billing/finance/audit regressions and real-data query diagnostics. Provider issuance and accounting cutover remain outside this increment.


[Accounting issuance verification](accounting-issuance-verification.json) records original grouping comparisons, reviewed frozen invoice/bill requests, race-safe reservations/numbering, partial acceptance, lost-response/lease recovery, exact replay and duplicate protection, immutable private evidence, actor attribution, reconciliation, provider failure classifications, production UI and read-only real-data performance checks. Local HTTP fixtures perform provider writes; no real Intuit posting or accounting cutover is claimed.


[Proposal proximity verification](proximity-verification.json) records the 2,500-board/13,000-target workload, real 18,984-target scope, brute-force and original-distance comparisons, GiST plans, current-snapshot/list pruning fixes, frozen Planner/map/PDF trees, source policy, bounded/lazy UI and connected regressions. [The current workflow queue](../feature-queue.md) links the source inventory and separates remaining list management from completed analysis.

Campaign location management: `locations-source-trace.json` records current PHP file hashes; `campaign-locations-parity.csv` maps business capabilities and the remaining explicit geocoding follow-up; `campaign-locations-verification.json` records disposable acceptance, query performance, regression and main read-only checks.

Reviewed coordinate enrichment: `location-geocoding-source.json`, `location-geocoding-parity.csv` and `location-geocoding-verification.json` capture source trace, business parity, fixture-only provider and durable recovery/application acceptance. Live provider activation requires the installation key.

Requested proposal formats: [source trace](campaign-formats-source.json), [production browser acceptance](campaign-formats-browser.json) and [aggregate verification/performance](campaign-formats-verification.json). Read [the workflow contract](../campaign-formats.md) for source behavior, intentional corrections and remaining commercial/lifecycle work.

Commercial/lifecycle/version/copy evidence (2026-12-14): [reviewed source hashes](campaign-commercial-source.json), [production Chrome](commercial-browser.json), [aggregate verification and performance](campaign-commercial-verification.json). The workflow contract is [campaign-commercial.md](../campaign-commercial.md). Mutation evidence comes from guarded disposable databases; main checks are read-only business inspection. Raw catalog exports, login data, full proposal payloads and private screenshots stay outside committed evidence. Original version baseline, independent graph-copy scope, provider/mail boundaries and next holds/reconfirmation work are explicit.


Availability holds/reconfirmation (2026-12-15): [source hashes and intentional corrections](confirmations-source.json), [actual original PHP comparison and read-only query sample](confirmations-source-comparison.json), [production browser acceptance](confirmations-browser.json), [aggregate verification](confirmations-verification.json) and [functional action map](confirmations-parity.csv). Tests use guarded disposable databases; raw source rows, credentials and private specification files stay outside committed evidence. Prepared notices are distinct from actual delivery; the remaining transport/history/asset gates are recorded in [the workflow](../campaign-holds.md).

Confirmation mail delivery/recovery: [source trace](confirmation-delivery-source.json), [SMTP/database race acceptance](confirmation-delivery-backend.json), [production UI and independently received exact TLS MIME](confirmation-delivery-browser.json), [read-only main preview](confirmation-delivery-main.json) and [aggregate verification](confirmation-delivery-verification.json). See [the runbook](../confirmation-delivery.md) for configuration, recovery, limits and explicit live/archive gates. No real vendor email was sent during QA.
