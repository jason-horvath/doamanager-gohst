# DOA Manager on GOHST

This is the Go/PostgreSQL replacement for DOA Manager. The current implementation includes staff authentication, the shared left-navigation shell and company/contact/inventory directories and a campaign workspace with market breakdowns backed by real partial legacy snapshots. Company/contact profile and billing editing, responsibility defaults, soft delete/restore, change history and Tiptap campaign brief editing are implemented. The workstream, notification bell/inbox, personalized event subscriptions and transactional activity for current edits are implemented. Vendor access now has explicit company memberships, single-use invitations and account self-service. The core RFP workflow supports staff recipient/batch publication, vendor drafts/autosave and submit/decline, and staff review/reopen with real migrated availability history. Financial workflows, remaining vendor campaign workflows, broader editing and the full legacy/file migration remain planned work.

Read [.ai/project/scope.md](.ai/project/scope.md) first, then the [migration plan](.ai/project/migration/plan.md) and [implementation status](.ai/project/migration/implementation-status.md). The target is DOA only; existing IDON production/charting stays in place.

Campaign Notes now supports imported history, formatted create/edit, search/sort/pagination, revision protection, audit and soft delete/restore at `/campaigns/{id}/notes`. All 2,291 original notes and 2,291 ownership rows are preserved in a separate source stream. Run `go run ./cmd/legacy export-notes -out tmp/private-notes.ndjson`, then `go run ./cmd/legacy import-notes -file tmp/private-notes.ndjson` against this application's development database after migrations. `go run ./cmd/legacy verify-notes` reports aggregate reconciliation; `python3 scripts/verify_campaign_notes.py` verifies commands and browser behavior in disposable databases. Source changes require a reviewed merge before reimport; shared cross-record edits require ownership review. The campaign [checklist](.ai/project/migration/evidence/campaign-summary-parity.csv) tracks remaining workflows section by section.

Campaign Contacts at `/campaigns/{id}/contacts` provides the four responsibility selections, vendor/contact defaults, inventory/media/history filters, expandable vendor groups, explicit native contact/vendor creation and selection history shared with RFP publication. Saves preserve omitted/filtered rows and reject stale revisions. Adding a business contact creates no account, membership or mail. `PATCH /api/v1/campaigns/{id}/contacts` accepts `items` with `contact_id`, the current `revision` (zero for an unassigned contact), and a complete four-boolean `roles` object; incomplete role objects are rejected to prevent accidental clearing. Run `python3 scripts/verify_campaign_contacts.py` for independent current-MySQL eligibility/default checks and isolated command/browser verification. Existing development source snapshots are retained; fresh-data reconciliation fixtures do not overwrite reviewed canonical CRM changes.

## Local development

Requirements: Go matching `go.mod`, Node/npm, Docker, and the `templ` CLI.

1. Copy `.env.example` to `.env`, set a unique database password and choose available app/database ports. Use `SESSION_STORE=file` locally. The default PostgreSQL port is 5547, separate from legacy MySQL.
2. Run `docker compose up -d postgres`.
3. Run `go run ./cmd/migrate run` against this application's **new development database**. This creates the foundation schema; it does not import legacy data.
4. Run `npm ci` and `npm run dev` in one terminal, then `go run ./cmd/web` in another.
5. Open the configured `APP_URL`. `/` is public; `/auth/login` signs in; `/dashboard`, `/account`, the directories and their APIs require an active staff administrator account.

On macOS, run Go and Vite independently of the terminal/Codex using the existing configured database:

```sh
./gohst dev:background  # start, or reuse the running service
./gohst dev:status      # check Go and Vite readiness
./gohst dev:logs        # follow build, app and Vite logs
./gohst dev:stop        # stop Go/Vite; leave databases running
```

This runs for the current macOS login session and installs no login item. After logout/reboot, start it again once the database is available. Normal `./gohst dev` reuses this service when it is already running. Database files, private uploads and sessions do not trigger source rebuilds; Go reloads keep the same Vite process. Asset host binding follows `VITE_ORIGIN` (or `VITE_HOST`), so browser URLs and the Vite listener stay aligned.

There are no shared/demo account passwords and no public registration. Provision an initial staff administrator with:

```sh
go run ./cmd/admin -email you@company.com -first-name First -last-name Last -password-stdin
```

Supply the password on standard input using your preferred protected input mechanism, then end input. It is not accepted as a command-line argument or printed. Provisioning adds a new account and fails on a duplicate email; it does not reset another person's credentials. External membership/invitation flows are a later identity migration milestone.

The local `.env` is ignored. Use runtime-provided secrets/identity in production. Do not copy legacy environment credentials or business exports into this repository. Do not run destructive migration commands against a business database.

## Business directories and editing

The [rich-text and extended CRM increment](.ai/project/migration/rich-text-and-crm.md) adds formatted briefs, reusable Tiptap editors, independent billing fields and normalized responsibility defaults.

The [CRM editing slice](.ai/project/migration/crm-editing.md) documents profile fields, revision/audit behavior and reproducible real-data verification with `python3 scripts/verify_crm_real_data.py`. Company/contact edits are independent from staff/vendor login identities.

The [market/summary increment](.ai/project/migration/campaign-markets.md) adds requested/selected market cards and market-scoped board navigation, with more source campaign settings.

The [campaign workspace](.ai/project/migration/campaign-slice.md) adds campaign briefs, flights, selection/removal history and exclusions. `rowStatus` is soft deletion, separate from business status; both have explicit filters. The [directory slice](.ai/project/migration/directory-slice.md) documents available screens/API routes, imported table counts and the development export/import commands. Apply all migrations before starting the current app. New checkouts show an empty directory until a snapshot is imported. The staff design reference is recorded in [.ai/project/ui-patterns.md](.ai/project/ui-patterns.md).

## Campaign contracts and insertion orders

Open a campaign's **Contracts** tab to prepare vendor orders or agency/advertiser agreements, select reusable billing profiles, manage custom lines/credits, notes and supporting documents, review/sign/issue versions, revise and prepare cancellation agreements. Existing facts, signatures and generated PDF bytes are retained. Vendors have company-scoped agreement access; staff record externally signed client/agency proof without client login accounts.

The local PDF/workbook adapters require Node, installed npm dependencies, Google Chrome and a private Python environment. Set them up with `sh scripts/contracts/setup.sh` (Python 3.10+); `CONTRACT_PYTHON` can select another interpreter. Private files default to `.local/contract-assets`; the read-only original root uses `ACTIVITY_ASSET_ROOT`. Adapters can be replaced for deployment through the service-owned ports.

After applying migrations, use `go run ./cmd/legacy export-contracts -out <private.ndjson>`, `import-contracts -file <private.ndjson>` and `verify-contracts` for the independent full source stream. It does not replace the campaign snapshot. Run `python3 scripts/verify_campaign_contracts.py` for source comparisons and disposable-database command/browser verification. See [workflow and legacy exceptions](.ai/project/migration/campaign-contracts.md). Mail/accounting delivery remains held.

## Vendor access foundation

Staff can manage access through `/vendor-access` or the Vendor access button on a vendor company profile. Company-specific administration uses `/vendor-access/companies/{companyID}`. An invitation creates a one-time copyable link; **no email is sent**. The new user sets a password, while an existing user signs in before accepting another company membership. Contact records and delivery responsibilities do not become login grants automatically.

Vendors sign in at the normal login page and use `/portal/companies`, explicit company routes and `/portal/account`. They can manage their own name/password; password changes invalidate older sessions. Company choice is explicit and works in separate tabs. Staff-only data/routes remain unavailable to vendor accounts. All current functionality is shared through UI/API services.

See [vendor access](.ai/project/migration/vendor-access.md) and `python3 scripts/verify_vendor_real_data.py` for real-data tests. Automatic email delivery, public recovery/email-change verification, delegated vendor managers and full RFP/hold/contract/POP workflows remain later milestones. This is access infrastructure for the replacement, not a production portal cutover.

## Activity and notifications

[Activity feed documentation](.ai/project/migration/activity-feed.md) covers `/activity`, `/notifications`, `/notifications/settings`, campaign activity and their shared `/api/v1` endpoints. The version-4 snapshot preserves all local activity events, inboxes, preferences and referenced document/order/POP/task tables. The event catalog includes recorded types and configured types without events; missing business modules do not hide historical entity context.

Use `ACTIVITY_ASSET_ROOT` for read-only previews of existing legacy documents. The storage interface supports a later GCS adapter. A reviewed legacy staff notification identity can be linked to an existing account in development with `go run ./cmd/activity -account-email you@company.com -legacy-user-id ID`; email equality alone never grants roles, account access or vendor membership. Other staff histories remain preserved until explicitly linked.

## Verification

```sh
templ generate
npm run build
go test ./...
go test -race ./app/routes ./app/services ./app/migration ./internal/render
go vet ./...
```

Browser checks require a running local web/Vite server and installed Chrome:

```sh
PLAYWRIGHT_BASE_URL=http://localhost:3030 npm run test:browser
```

Set the URL to your actual app port. Browser tests cover public access, protected routes, login rendering, password visibility and responsive layout. The Go route tests exercise successful login, CSRF, session rotation, shared UI/API profiles and revoked-account denial using isolated fixtures. Set `DOA_BROWSER_STAFF_EMAIL` and `DOA_BROWSER_STAFF_PASSWORD` in the process environment to include the authenticated directory browser case; it otherwise skips. Import tests can use a dedicated disposable PostgreSQL database as described in the directory documentation.

Production assets: `npm run build` compiles a shared Tailwind stylesheet and independent page entries. The public index loads no application JavaScript. Staff pages load a 2 kB notification enhancement; the workstream adds a roughly 4.8 kB interaction bundle, with its map renderer loaded separately only on request. Sign-in loads its own TypeScript bundle, and rich-text editing pages alone load Tiptap. `templ` sources and generated Go are kept together.

Set `APP_URL` to the actual public origin, including its port locally: production asset URLs use it and CSP requires the same origin. When testing a production build on a temporary port, override both `APP_PORT` and `APP_URL`.

## Branding

Original DOA branding was copied unchanged from the referenced legacy project into `public/brand/`; checksums/provenance are in `.ai/project/branding-assets.json`. GOHST remains the reusable framework in `internal/`; its starter marketing pages and logos have been removed.

The email [template refresh plan](.ai/project/migration/email-templates.md) preserves message content/routing/attachments while modernizing presentation. AI image tools, Gemini/Python planning, saved spreadsheet layouts, GCS file migration, charting and all other legacy DOA features remain tracked in the migration documents.

## RFP requests and vendor responses

Open a campaign and choose **RFP requests**. Select/review availability recipients per vendor, then publish individually or select vendors for an atomic batch. Vendors use their company workspace's **RFP requests** link to review the brief, save availability/rates and submit or decline. Staff can review and reopen/cancel responses. The local source's client deadlines are all past; the RFP deadline editor records reviewed extensions while retaining original source dates. No deadline extension was applied to the preview by the automated tests.

Publication creates held, provider-neutral delivery envelopes; **no email is sent automatically**. Full availability/recipient/response/draft/format source history is now in profile 5, with zero availability-field reconciliation differences. [RFP details](.ai/project/migration/rfp-workflow.md) records exact rules, validation and remaining mail/file/grid/selection/reconfirmation gates. Run `python3 scripts/verify_rfp_real_data.py` for isolated real-data command and browser tests.

This development instance's PostgreSQL uses private host-backed `.local/postgres/data` on port **5559**; `.env` and the optional Compose data-directory setting reflect it. Keep `.local/` intact: it contains live data and a private pre-RFP backup. The previous Docker database/container is retained. No other Docker service was restarted or pruned.

## Campaign documents

Open a campaign's **Documents** tab for private uploads, individually titled multi-file batches, metadata edits, replacement files, exact old-version downloads, ownership/history and campaign removal/restoration. Staff can reuse vendor evidence, prepare an ordered proposal attachment ZIP or copy a specific PDF/image version into Contracts. Vendor RFP responses link to company-scoped supporting files and explicit Vendor Shared campaign documents; proposal inclusion is a separate setting.

After migrations, `go run ./cmd/legacy export-documents -out <private.ndjson>`, `import-documents -file <private.ndjson>` and `verify-documents` manage the complete independent document stream without replacing campaigns. Uploads share `CONTRACT_ASSET_ROOT` (default `.local/contract-assets`); originals resolve read-only under `ACTIVITY_ASSET_ROOT`. Unknown remote paths are not fetched. Missing originals remain labelled and block packages/agreements that require them. Run `python3 scripts/verify_campaign_documents.py` for full preservation and disposable-database command/browser verification; `DOA_DOCUMENT_EXPORT` can select an existing private full export. See [workflow and remaining asset-transfer gates](.ai/project/migration/campaign-documents.md).

## Vendor response notes and uploads

Campaign **Vendor notes** preserves the original vendor response-note history, with search/vendor/date filters, detail, reasoned corrections and audit. Internal annotations are staff-only. Vendors reach their own notes from RFP responses and supporting Documents; additional notes and decline reasons are captured atomically on submission without changing prior quote receipts. Run `export-vendor-notes -out <private.ndjson>`, `import-vendor-notes -file <private.ndjson>` and `verify-vendor-notes` through `go run ./cmd/legacy` for the independent source stream, and `python3 scripts/verify_vendor_notes.py` for disposable verification. See [business workflow](.ai/project/migration/vendor-notes.md).

File forms use the shared dotted drag/drop area with keyboard browsing, selected names/sizes, clear selection and validation hints. Files upload only on explicit Save. The component lives in `views/components/forms/upload.templ`; declare its page asset or import `assets/js/components/upload-area.ts` in the page's existing entry. Server authorization, type/size checks and private version retention remain authoritative.

## RFP response coverage

Open a campaign's **Response coverage** tab for vendor/board completeness, available/unavailable/awaiting/unknown counts, search, market/status filters, per-board historical answers and request/vendor/document links. Maps load on request with board/target points, market jump, missing-coordinate counts and an accessible target list. Source queue entries identify the coverage cohort; they do not prove email delivery. Drafts remain separate from submitted answers.

Build the private read-only index with `python3 scripts/export_rfp_coverage.py --out <private.ndjson>`, then `go run ./cmd/legacy import-coverage -file <private.ndjson>` and `go run ./cmd/legacy verify-coverage`. This preserves all location/list/association fields and queue cohort counts independently of the campaign snapshot; it does not import email bodies or execute deliveries. Run `python3 scripts/verify_rfp_coverage.py` for disposable source/race/browser verification. [Workflow, counting definitions and cutover boundaries](.ai/project/migration/rfp-coverage.md).


## Proposal Grid Wizard and Campaign Fields

Open a campaign’s **Grid Wizard** tab to capture selected Media, campaign availability fields, eligible inventory or an uploaded CSV/TSV/XLSX/XLS/ODS; inspect sheets, review mappings/aliases and generate retained XLSX/CSV/TSV exports. **Campaign Fields** edits the ordered spreadsheet source headings. Captures and source/template bytes remain immutable; exports run in durable cancellable jobs with private checksum downloads. Uploads use the shared dotted drag/drop area.

`GRID_ASSET_ROOT` defaults to `.local/grids`; `GRID_PYTHON` uses the existing private workbook environment. Styled XLS/ODS destinations need `GRID_CONVERTER`, or use an XLSX template. Optional `GRID_ADVISOR_URL`/`GRID_ADVISOR_KEY` configure an explicitly requested, three-row mapping gateway; suggestions require approval. Original exported files still need transfer/reconciliation. Import the independent source with `python3 scripts/export_grid_source.py --out <new-private.ndjson>` and `go run ./cmd/legacy import-grid -file <private.ndjson>`. Run `python3 scripts/verify_campaign_grid.py` for disposable source/race/browser verification. [Detailed parity and operating gates](.ai/project/migration/proposal-grid.md).


## Proposal downloads and production documents

Open a campaign’s **Downloads** tab to download original photos, generate individual specification/shipping PDFs or build a market-by-market ZIP of specs, shipping sheets and campaign presentations. Use the global **Downloads** link for status across pages, cancellation, frozen retries and manual downloads. Completed files are available for 24 hours; missing assigned photos receive notices and a package is published only when all selected PDFs succeed.

`CAMPAIGN_DOWNLOAD_ROOT` defaults to `.local/downloads`. Install `scripts/contracts/requirements.txt` into `CONTRACT_PYTHON` (default `.local/contract-tools/bin/python`) for the offline spec renderer. Final campaign PDFs require configured street maps and available original images; labelled layout drafts remain available. `DOA_PRODUCTION_PHONE` optionally supplies the verified production contact. Run `GOFLAGS=-buildvcs=false python3 scripts/verify_campaign_downloads.py` for disposable source/race/browser verification. [Detailed functionality, intentional source corrections and remaining gates](.ai/project/migration/campaign-downloads.md).


## Proposal Production: printing and shipping

Open a campaign’s **Production** tab to review placements, edit printer/material/quantity/dimensions/design/ship-to plans, apply shipping methods to checked rows or all current placements, and prepare a frozen order. Download the credential-free production packet, record a verified external printer reference and import split-line status reports through the dotted upload area. Status history includes dates, quantities, product, shipping and tracking. Native plans do not change billing quantities or issued contracts.

Preserve the source with `python3 scripts/export_production.py --out <new-private.ndjson>` and `go run ./cmd/legacy import-production -file <private.ndjson>`. Run `GOFLAGS=-buildvcs=false python3 scripts/verify_campaign_production.py` for disposable source/race/browser checks. Optional `PRODUCTION_BRIDGE_URL`, `PRODUCTION_BRIDGE_KEY` and `PRODUCTION_BRIDGE_PRINTER_ID` enable a verified, printer-scoped HTTPS bridge; submission then requires explicit review/confirmation. It is disabled by default. Uncertain outcomes require reconciliation and never automatically resend. [Detailed functionality, protocol, source corrections and remaining gates](.ai/project/migration/campaign-production.md).
