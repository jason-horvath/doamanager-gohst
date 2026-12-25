# Project Overrides

This folder is the project-specific companion to `.ai/framework/`.

Use it in cloned applications to document rules that are specific to that application but still built on the same Gohst framework, for example:

- domain modules and route groups
- business-specific controller/service boundaries
- authorization rules tied to the project
- naming conventions for feature areas
- project-specific UI, content, or workflow constraints

## Precedence

- `.ai/framework/` defines reusable framework contracts.
- `.ai/project/` adds or narrows conventions for the current application.
- If a project rule appears to conflict with a framework rule, either the project rule is wrong or the framework has changed and `.ai/framework/` needs to be updated.

## Recommended Files

Add focused project docs here rather than one large file. Typical examples:

- `routing.md`
- `features.md`
- `auth-rules.md`
- `ui-patterns.md`

Keep `AGENTS.md` as the single top-level file that points agents to both framework and project context.

## Current Project Scope

Read [scope.md](scope.md) before implementation. The current target is a single DOA Manager application; IDON stays on its existing production system. This supersedes the initial two-installation proposal in the audit.

Legacy `rowStatus` is soft deletion, separate from business `status`; preserve independent states and unknown deletion timestamps. Every legacy business detail needs a parity disposition and acceptance evidence.

The platform is private for staff, with vendors as the only external human users. Preserve agency/advertiser business records and machine integrations without creating additional external portals.

Read [ui-patterns.md](ui-patterns.md) before building staff screens. It records the user's supplied sidebar/card reference; the AI Planner remains the reference for focused campaign tools.

## Mandatory record accountability

User direction (2026-12-12): fix legacy flaws while preserving business intent, and track user actions consistently. All new and existing business workflows must follow [record accountability](migration/record-accountability.md): appropriate created/updated/by metadata, soft deletion with deletion/restoration history, transactional before/after attribution and sanitized action logs. Missing historical dates/authors remain unknown. Immutable evidence, source archives and derived projections keep their distinct lifecycle contracts. This is a project-wide acceptance requirement, not optional polish.

## DOA Manager Migration Planning

### Workflow completion rule — user direction, 2026-12-06

Build the replacement one complete business workflow at a time. The campaign hub rooted at legacy `summary_proposal.php` is the current focus. Follow its tab loaders, includes, JavaScript/AJAX actions, class methods, data relations and downstream outputs; a clean overview or read projection does not establish functionality parity. Preserve business behavior and detail while replacing filename dispatch, mixed SQL/HTML, unsafe mutations and implicit authorization with the documented application architecture.

Before calling a section complete, record its source behavior, implemented UI and shared service/API commands, data/history preservation, validation and failure paths, authorization, and verification evidence. Track unimplemented actions explicitly in `migration/evidence/campaign-summary-parity.csv`. Complete and review a usable section before broadening the shell again. Notes is the first section under this renewed workflow; the financial/document sections retain their reconciliation gates.

Notes and the campaign Contacts workflow are implemented and verified. Contacts shares its role selections and revision/history rules with RFP tools. The staff Flights/creative assignment workflow is now implemented; read `migration/campaign-flights.md` for source rules, reconciliation and explicit production/contract boundaries. The Contracts/insertion-order workflow is now implemented, including billing profiles, explicit signing/issuance, revisions, cancellation agreements, private document versions and external signature proof. Read `migration/campaign-contracts.md` for financial exceptions and preservation evidence. General campaign Documents is now implemented with complete source ownership, private file versions, proposal packages, vendor uploads/sharing and immutable Contracts copies; read `migration/campaign-documents.md` for behavior and asset-transfer gates. Vendor response notes are now implemented, preserving the independent full source history, native RFP additional notes/decline reasons, staff-only annotations and correction audit; read `migration/vendor-notes.md`. Upload forms use the shared dotted drag/drop component described in `ui-patterns.md`. RFP response coverage, deferred awaiting-board/target maps and per-board response history are now implemented; read `migration/rfp-coverage.md` for evidence, deliberate source counting corrections and the separate mail-history gate. Campaign PDFs now has a staff export workflow with modern cover/maps/keys/one-sheets, durable background jobs and private version history; read `migration/campaign-pdfs.md` for missing-source-image and street-map configuration gates. Core staff Media selection/pricing/exclusions are now implemented, with source-preserving overlays, exact preview/apply calculations, inventory/response pickers, status restoration, audit and individual one-sheet exports; read `migration/campaign-media.md` for the detailed acceptance map and connected tools still pending. Proposal image/specification repair is now implemented, including the complete queue, dotted uploads, manual editing, reviews, exact starting/result versions, missing-data CSV/specification corrections and durable optional assisted previews; read `migration/campaign-image-repair.md` for source parity and provider/asset gates. Grid Wizard and Campaign Fields are now implemented with the full source/inspection/mapping/alias/preview/export flow, retained workbooks and template/history controls; read [proposal-grid.md](migration/proposal-grid.md) for exact parity, format and asset/provider gates. Proposal photo ZIPs, market specification/shipping/campaign packages and global Downloads are now implemented; read [campaign-downloads.md](migration/campaign-downloads.md) for source parity, immutable captures, retries, expiry and operating gates. The staff Production printing/shipping section is now implemented with detailed plans, frozen orders, reviewed dispatch/reconciliation and split status intake; read [campaign-production.md](migration/campaign-production.md). Vendor artwork delivery, live printer/provider acceptance, automatic polling, POP intake and other integration delivery remain separate tracked workflows. Recheck the original checkout's revision and working-file hashes before each source trace; update the ledger for newly found details even when the source revision is unchanged. Current status and scoped reconciliation evidence live in `migration/implementation-status.md`.

Start with [migration/plan.md](migration/plan.md) for the proposed greenfield PHP/MySQL → GOHST/PostgreSQL application migration. Its companion documents cover feature parity, shared UI/API services, routed navigation, database findings, exports, and implementation risks.

The plan and audit evidence are complemented by [implementation status](migration/implementation-status.md). Implementation is authorized; production cutover remains gated by full parity, import and asset reconciliation. Keep application business rules here; change `.ai/framework/` only when implementing a deliberate reusable framework change.

Integral infrastructure uses consumer-owned interfaces and replaceable adapters: mail, PDF/spreadsheet/contract rendering, storage, AI and integrations. Business workflows and canonical data must not depend on a selected provider. See [architecture](migration/architecture.md#replaceable-infrastructure-user-confirmed-2026-11-16).

Document catalog and new owner workflows follow [document library](migration/document-library.md): one master record, immutable files, typed durable associations, domain-specific lifecycle gates and complete parent/child audit history.

Proposal [Billing Dates](migration/campaign-billing.md) now projects current native flight/custom-line charges with exact arithmetic, review diagnostics, bounded matrix/detail pages and private CSV. TypeScript is preferred for browser behavior; use page/component entries only where the associated controls render. Missing financial-history reconciliation, payments, invoice/provider exports and cutover acceptance remain separate gates.

The staff [campaign map](migration/campaign-map.md) now provides selected/map-only geography, distinct physical pins, client targets and distances, completed-campaign purchase context, paginated keys, shared HTML/API/CSV data and connected asset workflows. Source definitions, intentional corrections and measured query improvements are documented there. TypeScript/browser-source and shared-upload conventions are enforced in the typecheck/build pipeline.

**Next user-prioritized proposal feature: the complete [AI Planner](migration/proposal-planner.md)**, moved from the old Media modal to its own screen. Preserve solver-only, Python DOA Signal, Gemini re-rank and compare modes, the detailed map/card review and lazy thumbnails. Full [ZIP/county/market geography and demographics](migration/planner-geography.md) must migrate with it; centroids are not a substitute. This priority supersedes proceeding directly to saved-map drawing tools after the map increment.

The [geography foundation](migration/planner-geography.md#implemented-native-geography-increment) is implemented: all source mapping tables and both full polygon datasets are imported, with exact geometry reconciliation, indexed services/APIs, batch point classification and lazy TypeScript proposal-map layers. This does **not** complete the broader AI Planner/DOA Signal migration. Preserve the four-engine/card/commit acceptance list in `proposal-planner.md` when continuing that screen.

The core [AI Planner / DOA Signal workflow](migration/proposal-planner.md#implemented-signalnative-workflow-december-1213-2026) is implemented: durable frozen runs, actual local Python ranking, native constraints, lazy card/map review and reviewed atomic proposal-selection commands. Full-source parity still requires the explicitly tracked advanced/Gemini/compare/training gates. [Integration settings](migration/integration-settings.md) is implemented at `/admin/integrations`: one installation-wide configuration, encrypted database credentials, explicit deployment overrides, revision/idempotency and redacted audit. No HTTP host selects a settings bank or database.

## Current continuation guide — 2026-12-15

Use [the maintained feature queue](migration/feature-queue.md) for the current workflow order and source inventory links; earlier next-feature labels above are historical. Availability holds/reconfirmation and precise vendor response reset are the current delivered increment. Reviewed confirmation delivery/recovery is also implemented; vendor artwork/POP intake is the next connected workflow.

Campaign location management: [architecture and workflow](migration/campaign-locations.md), [source/action map](migration/evidence/campaign-locations-parity.csv).

Reviewed coordinate enrichment: [workflow and operating limits](migration/location-geocoding.md), [acceptance](migration/evidence/location-geocoding-verification.json).

Proposal requested-format editing is implemented at `/campaigns/{id}/formats`; read [campaign formats](migration/campaign-formats.md) for source preservation, shared RFP/coverage eligibility, preview/save and actor history. Continue from [the current queue](migration/feature-queue.md) for remaining commercial and lifecycle commands.

Proposal [commercial details/lifecycle/versions/duplication](migration/campaign-commercial.md) now supports reviewed field and scoped-reference editing, transactional inline product/buyer creation, ordered markets/audiences, independent stages/deletion, immutable version comparison/download and complete reviewed planning copies. Source snapshots remain immutable; current connected readers use effective values and new proposals have durable native identities. Follow [the continuation queue](migration/feature-queue.md) for the next connected workflows.

Availability [holds/reconfirmation](migration/campaign-holds.md) is implemented at `/campaigns/{id}/confirmations` with a company-scoped vendor portal. Partial accepted/declined/backup answers, expiry, production details, dotted private specifications and inline shipping connect to current Flights/Media availability. Staff can review and acknowledge resetting exact selected responses from one vendor/respondent, retaining prior evidence and blocking stale forms. Prepared notices remain distinct from actual email delivery. See [the action map](migration/evidence/confirmations-parity.csv) and [verification](migration/evidence/confirmations-verification.json).

[Confirmation email delivery/recovery](migration/confirmation-delivery.md) is implemented with encrypted SMTP settings, exact reviewed recipient/MIME, verified TLS, separate attempt/acceptance evidence, safe cancellation and explicit unknown-outcome recovery. No mail sends merely from viewing a page or preparing notices. Main installation mail remains disabled until configured and notices explicitly approved; live relay and complete legacy mail archive remain separate gates.

User priority (2026-12-15): [application-wide email reliability](migration/email-platform.md) now precedes the next unrelated screen. Confirmation delivery is the working foundation; other message types must share its reliability mechanisms rather than receive independent sender implementations. Follow the updated feature queue for consolidation, safe retries, provider evidence, operations and full historical mail preservation.
