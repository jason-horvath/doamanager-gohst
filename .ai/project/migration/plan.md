# DOA Manager: greenfield GOHST migration plan

Audit date: November 16, 2026. Status: implementation started; full migration remains gated by parity and data/file reconciliation.

Current scope: **DOA Manager only**. [scope.md](../scope.md) supersedes the initial two-installation proposal. Existing IDON production and charting remain in place; IDON comparison data below is audit evidence, not a cutover target.

## Direction

Build a new application in Go on GOHST with PostgreSQL, templ, Tailwind, and page-specific TypeScript. Preserve existing capabilities and historical evidence while replacing the legacy application's structure. The PHP code is evidence of behavior, not a blueprint for new packages or pages.

Staff UI, the vendor portal, machine integration APIs, exports, and workers must call the same application services. This is a private platform with vendors as the only external interactive users; agency/advertiser/client records remain staff-managed business data. Authorization, calculations, state transitions, and transactional writes belong in those services. A UI request must not need to call the application's own HTTP API to reach them.

Use a modular monolith: one application codebase, a web process and a worker process, PostgreSQL, private Google Cloud Storage, and optional Redis for shared sessions/rate limiting. Retain GCP as the production platform and Python signal as an explicit AI dependency. Domain modules should have explicit ownership without introducing distributed transactions or a service deployment for each feature.

Build incrementally in the new repository. The final replacement is greenfield; incremental delivery is how feature parity and migration correctness will be demonstrated. A successful campaign screen alone is not the replacement application.

## Documents and evidence

| Document | Purpose |
| --- | --- |
| [Feature parity](features.md) | Domain coverage, portals, integrations, reports, and acceptance rules |
| [Architecture and routes](architecture.md) | Shared services, company authorization, routing, monitoring, Tailwind, TypeScript |
| [Database redesign](database.md) | Measured data issues, PostgreSQL opportunities, proposed entities, migration |
| [Documents and spreadsheet exports](exports.md) | Database-driven layouts, formulas, PDF rendering, workbook import/export |
| [External identity and contacts](identity.md) | Reliable invitations/login/recovery, company memberships, responsibilities and recipients |
| [AI and UI direction](ai-and-ui.md) | Gemini/Python contracts, training migration, shared planner commands, Planner-led UI |
| [AI image tools](ai-image-tools.md) | Required editor actions/options, scoring, saved originals, POP history/restore and GCS migration |
| [Files and GCP](assets-and-gcp.md) | Irreplaceable files, GCS, manifests/checksums, historical links and deployment |
| [Full export/import](data-export-and-import.md) | Complete historical data export, staging, repeatable import and reconciliation |
| [Email delivery](email-delivery.md) | Queue stalls/five failures, reliable delivery and historical mail preservation |
| [Email templates](email-templates.md) | Visual refresh with behavior parity; direct authenticated resource-ID links |
| [Implementation status](implementation-status.md) | Completed slices, validation and remaining milestones |
| [CRM editing](crm-editing.md) | Canonical profiles, deletion/revisions/audit, real-data reconciliation and isolated mutation checks |
| [Campaign workspace](campaign-slice.md) | Campaign/flight/selection/exclusion read parity, expanded snapshot, pricing gap and full workflow checkpoints |
| [Read-only directories](directory-slice.md) | Implemented six-table snapshot, staff shell, directory UI/API and safe import commands |
| [Findings](findings.md) | Concrete source defects, risks, GOHST prerequisites, audit limitations |
| [Evidence index](evidence/README.md) | Machine-readable source/API/navigation/database inventories and aggregate checks |

## What was inspected

Legacy source: `/Users/jasonhorvath/LocalDev/DOA/doamanager`, source revision `aee0add4` plus the working files present during inspection. Destination: this GOHST starter. Its framework/application boundary and `.ai/framework/` guidance remain authoritative.

The local `multi-host-doamanager-mysql-1` and `multi-host-idon-mysql-1` containers were stopped when the audit began. Only those database containers were started. PHP, nginx, mail senders, schedulers, and external integration workers were not started for this audit. Queries used read-only transactions and statement time limits; no application records or schemas were changed. Credentials were consumed locally and are excluded from these documents and evidence files.

Findings concern local snapshots, not current production. Both MySQL instances report 8.4.6 and permissive `NO_ENGINE_SUBSTITUTION` SQL mode. Production cron configuration, deployed feature flags, remote document stores, actual partner usage, and all business workflows still require verification.

| Local application database | DOA | IDON |
| --- | ---: | ---: |
| Application base tables | 245 | 165 |
| Application views | 34 | 10 |
| Proposals/campaigns, exact count including inactive | 29,668 | 1,468 |
| Inventory records, exact count including inactive | 72,049 | 72 |
| Flight records | 35,473 | 2,104 |
| Spreadsheet layouts, all statuses | 21,185 | 27 |
| Spreadsheet field definitions, all statuses | 161 | 137 |

The separate `doa_map_data` schemas contain 12 and 7 base tables respectively; each server also has a `site_router.installations` table. The DOA server contains a leftover Play Logs test database, excluded from migration scope. Database inventories include geography and site routing, not just the primary application tables.

The initial source inventory lists 1,623 candidate PHP/JS/SQL files after explicit dependency/output exclusions. The API inventory identifies 180 registrations/branches, including constant-expanded Play Logs and partner routes. These are discovery coverage counts, not proof that every file is reachable or every operation has been behaviorally verified.

## Decisions proposed now

1. **Shared services:** resource-specific application services and repositories under `app/`; thin UI/API adapters; services own authorization and transactions.
2. **Single DOA application:** no host-selected IDON code paths. Preserve DOA company/agency/plant permissions and multi-company external membership. Leave IDON production/charting untouched.
3. **Real routes:** resource paths, explicit methods, controller-owned `RegisterRoutes()`. Query strings remain for search, filters, pagination, sorting, and selected tabs where appropriate, never filename dispatch.
4. **Modern UI:** server-rendered templ pages, Tailwind as the only application styling system, scoped ES modules, full-page navigation by default. Use the newer AI Planner as the main visual/interaction reference; preserve useful campaign context and work density while redesigning the interface.
5. **Exports are core features:** database-managed layouts, formulas, multi-sheet campaign exports, PDFs, signed records, and Grid Wizard all have explicit parity gates.
6. **One durable job mechanism:** PostgreSQL-backed claims, leases, retry policy, progress, and outbox delivery for document generation, ingestion, notifications, and synchronization.
7. **Data repair is explicit:** no silent deletion, date correction, layout selection, duplicate merging, or financial recalculation during import. Produce exception reports with a traceable decision for each class of anomaly.
8. **No feature silently retired:** disabled modules, awkward reports, direct PHP endpoints, and older file formats remain tracked until replaced or explicitly retired by the owner.
9. **Reliable external accounts:** separate authenticating accounts from company contacts; verified explicit memberships, transactional invitations/recovery, deterministic company context and self-service. Contact responsibilities remain business data, independent from access roles.
10. **Files are a release gate:** preserve originals and historical versions byte for byte, reconcile database references, migrate to private GCS with checksums, and verify historical links. Regenerate only proven reproducible derivatives.
11. **All existing business data:** full consistent export and a repeatable importer are required. Preserve historical/inactive rows and original values/provenance; no fresh-start launch or implicit data pruning.
12. **Email reliability:** shared notification/outbox delivery services, explicit retry/dead-letter/unknown states, and observable recovery. Import all mail history without automatically resending old unsent/failed records.

PostgreSQL 18 with a supported PostGIS build is the proposed target; verify hosting and extension availability before locking versions. This is not required simply because 18 is newer: PostgreSQL 16 in the current compose file can support the core relational/spatial design if hosting dictates it. Pin the selected engine/extensions and test the actual deployment image. Do not deploy a release candidate.

## Delivery phases and exit gates

| Phase | Concrete deliverables | Required exit evidence |
| --- | --- | --- |
| 0 — Behavior and migration contracts | Trace source inventory; API contracts; report catalog; classify flags/dormant modules; export fixtures; deployed cron/integration inventories; production file/bucket manifests; identity-resolution analysis; full export specification | Every discovered item classified; historical data/file sources accounted for; remaining unknowns visible |
| 1 — GOHST foundation and UI shell | Framework asset/auth/request-state/GCS fixes; dependency injection; installation resolution; account/membership/invitation/recovery services; errors; observability; jobs/outbox; OpenAPI; Planner-led Tailwind primitives | DOA company-scope isolation, multi-company onboarding/recovery/concurrency, UI/API authorization and production asset tests; one read-only inventory slice end to end |
| 2 — Reference data, CRM, inventory and maps | Companies, contacts, users/teams/plants, inventory, geography, locations/lists, images/documents, search, imports, ownership history | Scoped UI/API results agree; inventory import rehearsal and file reconciliation; representative map/proximity parity |
| 3 — Campaigns and vendor collaboration | Proposal lifecycle, flights, selections, pricing, availability, RFPs/drafts, vendor responses, holds, reconfirmations, staff-managed agency/client work | Staff → vendor response → selection → internal review workflow passes; concurrent booking rules and audit verified |
| 4 — Commercial documents, exports and operations | Layout editor/migration, Grid Wizard, XLSX/CSV, proposal PDFs, contracts, IOs/signing, printing, creative workflow, POP/evidence/history, charting and playlists | Saved-layout/formula golden cases pass; rendered PDF review; immutable signed records; one full campaign from intake through evidence |
| 5 — Billing, partner APIs and automation | Billing profiles, QuickBooks/export behavior, RapidRoute election/handoff, partner/inventory APIs, Play Logs, reliable mail delivery/admin recovery, scheduled reports/reminders/sync | Finance reconciliation, queue load/outage/recovery/duplicate-effect tests, partner contracts, approval-only playback, job recovery |
| 6 — AI/intake/reporting completion | Planner and deterministic solver, assistants/reporting, intake and email review, image assistance, remaining reports/tools | Deterministic facts/commit gates; source pointers and audit; report catalog complete; flags preserve intended behavior |
| 7 — Full migration rehearsal and launch | Full historical exports and repeatable imports; anomaly resolution; GCS byte/version/checksum reconciliation; final data/file deltas; mail carryover review; backups/restore; DOA launch | Relational and byte-level reconciliation signed off; no unknown parity items or unintended sends; timed rehearsal/restore; monitored launch |

Phases can share groundwork: contract tests for integrations, finance, exports, and AI begin in phase 0, even if implementation comes later. Dependencies can change ordering, but scope is not dropped to meet a phase boundary.

Do not quote a calendar estimate from source size. Estimate after phase 0 using verified workflows, partner obligations, fixture coverage, and the first completed vertical slice. Documents/spreadsheets, data cleanup, and tenant-specific behavior are significant work, not final polish.

## Feature-parity definition of done

- Every inventory item has a target owner, route/service or replacement, and evidence; no unexplained `requires_behavior_trace` or `unverified` items at cutover.
- Each workflow documents actor, installation/company scope, inputs, outputs, status transitions, calculations, documents, notifications, integration calls, retries, failure recovery, and exceptions.
- UI and API operate through the same authorized services and calculations. Independent UI/API implementations of a business rule fail review.
- Permissions are tested for applicable private staff roles, vendor memberships and scoped machine integration principals, including negative cross-company cases and vendor denial from staff tools. Agency/advertiser contact types and historical share keys cannot confer portal/staff access.
- Financial values reconcile at campaign, flight, vendor, and invoice/export level with explicit rounding and inclusive-date rules.
- Every saved spreadsheet layout and custom heading has a mapped target or an explained exception. Generated workbook values/formulas and document content receive representative fixture coverage.
- Original signed documents, POP versions, uploads, provider IDs, and audit evidence remain accessible with authorization and correct identity mapping.
- External onboarding/recovery, self-service, explicit company context and responsibility-based recipient routing pass independently of internal staff access.
- Every historical source row is accounted for; old campaigns, documents, layouts and mail history remain usable, not merely retained in an inaccessible dump.
- Production file/object manifests, checksums, object generations and links reconcile, including final deltas and explained missing-file exceptions.
- Old links and APIs have an explicit redirect/adapter or an approved retirement; no replay of state-changing legacy GET requests through redirects.
- Jobs survive restarts, do not publish duplicate contractual/financial effects, and expose progress/failure/retry details.
- Navigation, downloads, deep links, browser back/forward, accessibility, and page-specific bundles pass browser checks.
- Import can be rerun on a disposable target with deterministic results, clear exception counts, and a successful backup restore rehearsal.

## Cutover policy

Develop against disposable PostgreSQL databases and snapshot extracts. Compare read-only legacy/new views and generated artifacts without sending customer/vendor email or writing to partners. Never allow both applications to own writes to the same workflow without a designed synchronization contract.

Default to a bounded write freeze per installation: stop legacy writers/jobs; take a consistent final snapshot and asset manifest; import/reconcile the final delta; verify sequences and links; switch that installation's traffic; enable one set of workers/integrations; watch functional and operational checks. A shorter freeze requires measured delta capture, especially for tables without primary keys or trustworthy update timestamps. It cannot be assumed from `updatedAt` alone.

Rollback before new writes can switch traffic back to the frozen legacy database. After new writes or external effects, switching DNS back loses data unless a tested reverse reconciliation/replay procedure exists. Define that boundary, the recovery decision maker, RPO/RTO, backup locations, and write-forward/repair procedure during rehearsal.

IDON is outside this cutover. Its existing production/charting remains untouched; retain the audit findings for a separately authorized future migration.

## First implementation milestone

The shared-service/account foundation, DOA branding, routed landing/login, page-specific production assets and [read-only directory slice](directory-slice.md) are implemented. The directory slice imports six complete local source tables, uses indexed PostgreSQL read models, and serves company/contact/inventory list/detail through templ UI and the API. It is restricted to administrators. Full migration, granular staff/company permissions and inventory export-layout parity remain further work; do not mark those completed with the directory slice.

In parallel with that foundation, prototype the full export/import on disposable targets and start production data/file manifest collection. Identity/onboarding and mail reliability are foundation work, not optional post-launch cleanup. No production export/transfer is executed by these planning documents.

Before that milestone expands into campaign writes, complete representative campaign/flight pricing and export fixtures. Preserve DOA identity boundaries and implement the authenticated legacy-link policy. Remaining business questions are recorded in the companion documents; they do not require speculative answers to build the read-only slice. IDON is excluded from implementation.

Current increment: [rich-text briefs, billing and contact responsibilities](rich-text-and-crm.md). Provider interfaces for mail/documents/maps/storage/AI are required by the user; campaign PDF map/ZIP/image parity remains in the full replacement scope.

Hard cutover gate: [purchase/financial history and improved analytics](financial-history.md), with complete source/file preservation and verified relationships. Nothing in a partial UI slice authorizes excluding old data.

Latest user-directed build order: [campaign market/summary clarity](campaign-markets.md), then vendor access foundation. Preserve and port [ActivityFeed/notifications/full campaign history](activity-feed.md), following the newer legacy UI references.

After the market increment, prioritize the staff activity feed/notification inbox from the user's latest references, then vendor identity/onboarding. Both remain required foundations; this ordering does not remove the identity or full history obligations.

Activity increment delivered: workstream, preserved event/entity catalogs, personal inbox/bell/subscriptions and atomic activity from current CRM/brief commands now run on the real version-4 source snapshot. See [implementation and remaining parity](activity-feed.md). Vendor identity/onboarding remains the next foundation milestone; historical field-level campaign/financial logs and full module workflows remain open.

Vendor access foundation delivered on 2026-11-17: explicit memberships, safe first-time/existing-account invitation acceptance, company choice, account self-service and session invalidation. See [implementation and remaining gates](vendor-access.md). Next: staff-to-vendor RFP requests and vendor responses with exact business/recipient/availability parity; delivery/recovery and full commercial workflows remain tracked requirements.

RFP increment delivered on 2026-11-17: [core requests and vendor responses](rfp-workflow.md), campaign recipient selections/defaults, atomic selected-vendor batches, draft/autosave, exact quote periods, submit/decline/locks, reopen/cancel, audited deadline changes, shared UI/API policy and full profile-5 availability/recipient/response/draft/format preservation. Remaining RFP parity gates include live mail, file/spreadsheet workflows, staff financial selection and reconfirmation/holds.
