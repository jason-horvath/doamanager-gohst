# Feature-parity inventory and acceptance

Status: discovered domains, proposed target ownership. Every row below needs detailed behavior cases; source presence is not proof of deployment or completed parity. The source/API/navigation CSVs are the starting ledger, not a finished requirements specification.

Access scope: private staff application, with vendors as the only external interactive users. Legacy agency/public/share entrypoints remain source evidence for tracing underlying business behavior, not requirements for extra human portals. Preserve machine integration contracts separately. See [current scope](../scope.md).

## Domain coverage

| Domain / proposed service | Legacy evidence | Capabilities to preserve and prove |
| --- | --- | --- |
| Identity and access | `class.user.php`, `class.contact.php`, `config.php`, `class.menu.php`, portal login | Private staff roles; vendor-only external portal access; company/plant/team restrictions; account setup, validation, expiry, reset, company switching; explicit support access if needed; agency/client contact types do not grant logins |
| Application configuration | `.env`, `.idon.env`, `site_router.installations`, host branches | DOA branding/legal settings, feature flags, agency/vendor/plant behavior, trusted deployment config and CLI behavior; IDON host switching is intentionally excluded by current scope |
| CRM | Company/contact/product/association/note/activity classes; `edit_*`, `summaryCompany_*`, CRM calendar | Vendors, agencies, advertisers, corporate/parent companies, printers, competitors, contacts/responsibilities, products, notes/documents, goals, sales assignment, dispositions, lead imports/exports and reminders |
| Inventory | Billboard/structure/contact/filetype/bustype classes; inventory import/edit/search | Physical unit/face identity, vendor ownership, unit IDs/GeoPath IDs, types/dimensions/specifications, pricing/history, restrictions, status, availability, images/spec sheets, custom sheets, contact links, repair/transfer history |
| Geography and locations | `mapping/`, map/market/location/list classes, `core/Geography/` | Markets/DMAs/CBSA/counties/ZIPs; polygon boundaries and layers/shapes/KML; POIs/location lists; radius/proximity; maps, pin styles, overlays, public/shared maps, market rides |
| Campaign lifecycle | Proposal class, `edit_proposal.php`, `summary_proposal.php`, proposal subviews | Proposals/jobs/marketing materials; versions and status; client/agency/product/owner/CSR/team; targeting, budget, instructions; dates/flights; selected/not-used/blacklisted inventory; activity and change history |
| Availability/RFP | Availability, vendor response, draft and real-time availability classes; queue scripts; portal RFP | Draft/autosave; vendor-specific requests; grids/response uploads; rate types, availability dates and notes; unit additions/substitutions; hold requests, expiry and rejection/backup dates; reconfirmations; reminders and response coverage maps |
| Campaign pricing | Proposal, availability, proposal billboard/details, flight/date and billing views | Vendor quote/client rate/commission/profit, cycles/proration, spots/capacity, production/install/copy-change/agency/other fees/taxes/photo fees; original vs current values and commercial snapshots |
| Contracts and insertion orders | Contract/IO/line-item/approval classes, agency/vendor contract pages, `core/Contracts/` | Advertiser/agency contracts and vendor IOs, signatures/initials, revisions, line ordering, uploaded spreadsheet ordering, billing addresses/profiles, additional line items/notes/docs, receipts and email delivery |
| Documents and exports | `ProposalSpreadsheet`, field/layout tables, PDF scripts, `core/OneSheet/`, `core/GridWizard/` | Saved export layouts, custom headings, dynamic demographics and calculations; multi-sheet workbooks, campaign/inventory/location exports; proposals/maps/spec sheets/one sheets/contract/POP/affidavit PDFs; ZIP archives; existing PowerPoint/report generation |
| Creative and production | Creative/content-order/dynamic-content/production-status classes; printing/IO subviews; portal uploads | Creative dimensions/assets, proof/approval, printer orders, ship-to details, due dates, installation/printing status, copy changes, creative upload, playlist/content scheduling and FTP/Mbox exports |
| POP and image workflows | `billboard_pop`, `proposal_pop`, POP queue, image editor/history, `pop_*` tables/flags | Campaign/flight evidence requirements, requests, uploads, installation date, original/edit/version/restore history, approval/rejection, captions/layout, affidavits, reports, email delivery and download bundles; newer workspace tables must be traced to their owning source |
| Playback verification | `core/PlayLogs/`, `core/UniLED/`, API/Postman manifests | CSV/TSV/XLSX upload, source profiles/mapping, timezones/DST, individual plays/hourly/timestamp observations, exclusions/errors, validation/submission/staff review/correction/replacement; publish only approved data; partner-scoped credentials/campaign IDs, plays/hourly/inventory feeds |
| Billing/accounting | Billing reports/views, QuickBooks classes/exports, billing profiles | Invoice/bill generation/export and errors, number preferences/ranges, exported item history, one invoice per unit vs standard billing, agency memo templates, vendor address overrides, period/month/year reports and reconciliation |
| RapidRoute | `core/VendorBridgeLoan/`, portal IO/signature hooks | Per-vendor-contract election, terms versions/signing/inherited revisions, discount and eligibility calculations, document attachments, read-only accounting handoff; do not invent a new bank/payment engine |
| Integrations | DoMedia, GeoPath/TAB, QuickBooks, Ampcus, ApparatiX, Adstruc/Cortex, Circle Graphics, Radar, Tremendous and other integration classes/config | Determine each actual consumer, inbound/outbound flow, IDs/mappings, auth/signatures, rate limits, errors/retries, schedules, callbacks, and feature state; obsolete vendor names do not prove obsolete behavior |
| Notifications and queues | Email/mass-email queues, automation, mail/cron scripts, templates | Email/SMS and mass messages, attachments, delivery scheduling/failure/open tracking, unsubscribe/opt-in, notifications and preferences, periodic reminders, duplicate-effect prevention |
| Activity and monitoring | ActivityFeed and UserActivity modules, dashboard/report pages | Business activity/feed filters and notifications, calendar/tasks/due activity, user sessions/idle periods/events/daily summaries, retention/purge preview and admin reporting |
| AI planning and reporting | `core/AI/`, `summaryProposal_aiPlanner.php`, Perfect Plan APIs | Deterministic inventory pool/availability/impressions/quotas/dispersion solver; advisory ranking and explanations; explicit user-approved commits; parameters and versions; chat/history/attachments; guarded reporting SQL; workflows/provider fallback/cache/audit/cost/feedback/training exports |
| Intake and Email Wizard | `core/ProposalIntake/`, `core/EmailWizard/`, DoMedia adapter, RFP drafts | Source dedupe, polling/review/claim, format/market/company mapping, agency creation/overrides, ZIP targeting, preview/create/link/reset; Gmail sync/classification/attachments/entity matching/action proposals with approve/reject; preserve disabled state |
| Image assistance | BillboardImage/ImageWorkflow, AI description/image providers, Street View tools | Inventory description/geocode assistance, photo analysis/scoring, panel selection, editing/remastering/vendor-badge removal, sales ad creative and POP editing, human review, original retention and provenance; [action/options/history acceptance](ai-image-tools.md) |
| Reporting/admin | `report_*`, saved reports, admin tools, data connection/API mapping screens | All discovered reports/filters/export formats, user/team/settings/template administration, lookup maintenance, data maps, cleanup/repair tools, audit receipts and operational diagnostics |

Do not collapse all status values into a single active flag or all inventory/campaign associations into a single row before their meanings are understood. A hold, an available quote, a selected unit, an actual placement, and observed playback are different facts.

## Vendor portal migration

`vendor-actions/index.php` has 31 registered selectors including a conditional home page. It also embeds account switching/password setup/reset, discount election, and receipt generation outside the selector table. `vendorBridgeLoan.php` and `agencyContract.php` must be traced from their call sites even though they are not literal `$pages` registrations.

| Old `a` selector(s) | Proposed destination / workflow |
| --- | --- |
| `home`, `login`, `create-pw` | `/portal`, `/portal/auth/login`, scoped invitation/password-setup flow |
| `company-details`, `users`, `user`, `cell-phone` | Company settings and authenticated membership/contact settings; preserve responsibility and mobile notification preferences |
| `rfp`, `rfp-grid`, `avails`, `brief`, `submit-response` | Campaign RFP workspace with grid/list modes, brief, autosave, review and submit |
| `hold-request` | Campaign hold requests and explicit response/expiry handling |
| `io`, `contract` | Authorized document detail, initials/signature, revision history and receipts |
| `dim`, `creativeSizes` call sites | Campaign creative upload/specifications; trace `creativeSizes.php` outside the selector map |
| `pop`, `play-logs` | Separate campaign POP and Play Logs tasks, with their existing approval boundaries |
| `campaign-images`, `campaign-documents`, `mapping`, `campaign-dashboard` | Authorized vendor campaign assets/documents/maps; trace legacy agency views into staff-managed workflows without creating an agency/public portal |
| `images-needed`, `inventory-audit`, `update-inventory`, `missing-data` | Inventory task list, spreadsheet import/review and missing-data/photo workflows |
| `search-billboards`, `edit-billboard`, `search-locations` | Authorized vendor inventory/location search and editing |
| `discount-agency-program` | Program settings/election, independent of contract-specific RapidRoute |
| `inv` | Registered target `selectInventory.php` is absent locally; investigate callers and deployed behavior before replacing/retiring |

Preserve company switching and staff assistance without trusting long-lived URL private keys as identity. New portal services validate that the actor can access the requested campaign/order/unit/company on every command and query. Uploaded records are scoped and reviewed before affecting master inventory or publishing playback.

## Report catalog to preserve

The inventory includes 47 root `report_*.php` files, including variants/older implementations; filenames alone do not establish 47 distinct live products. Classify aliases and obsolete versions explicitly. Major groups:

- Agency outreach/revenue, win rates, lead status, client activity/monthly summaries, call lists/calendar/reports, user goals and year-over-year reporting.
- Billing monthly/MOM/period reports, QuickBooks invoice exports, vendor monthly/spend by media, agency/vendor/client rates and campaign exports.
- Inventory usage/top producing/audits/missing data/photo quality/approval/editing, network health, market change/rates, vendor-specific reports, proposed/booked units and campaigns by unit.
- Charting/content/quarterly holds, image/POP reports, market rides/maps, demographics, custom/saved reports, presentation and workbook outputs.

Each report needs known filters, scope, grouping, date semantics, formulas/rounding, permissions, sort order, drill-down links and download outputs. Use shared query/calculation packages with its transactional source; materialized reporting projections require a defined refresh/freshness contract.

## Integrations and automation acceptance

Build an integration register from code plus deployed configuration. For each adapter record installation/company, external account/ID mapping, credentials owner, enabled state, direction, contract fixtures, schedules, retry/dead-letter handling, and side effects. Do not contact partners or send real email during characterization.

Enumerate deployed cron separately from the 41 root `cron.*.php` source files. There are also workers/bin scripts and HTTP-triggered PDF/POP queues. A file called `daily` may orchestrate other scripts. Code presence neither proves a schedule exists nor that it is safe to disable one.

Preserve feature gates. The inspected local schemas lack Email Wizard and Vendor Bridge Loan tables despite code/migrations being present, while DOA has newer POP workspace tables and IDON lacks many newer modules. Reconcile code, migrations, databases and deployed flags; never label a source-only feature "working in production" without evidence.

## The parity ledger

Seed the ledger from all evidence CSVs. Each tracked capability receives a stable ID and:

- Source entrypoint/call path plus related SQL tables, scripts and external contracts.
- Actor/installation/organization scope and positive/negative permissions.
- Inputs, outputs, errors, state transitions, monetary/date rules and side effects.
- Target service/controller/routes, target schema mapping, and status.
- Sanitized fixture/browser scenario/API contract/document artifact and expected outcome.
- Disposition: preserve, replace with a simpler workflow, alias, known bug with intentional correction, or retirement explicitly approved by the owner.

No empty target/disposition or unverified item can be hidden by a module being marked complete. Read source beyond menus: AJAX handlers, standalone files, public download links, integration callbacks and background jobs often hold business behavior. Record undocumented edge cases during user walkthroughs.

Preserve current regression suites as clues and fixture sources: ProposalIntake concurrency/duplicates/ZIPs, PlayLogs contracts/credentials, VendorBridgeLoan calculations/signing, POP history/installation dates/ZIPs, document download/names, workbook contract sorting, billboard repair, inventory status, geography overlays and browser flows. Port useful behavior tests rather than reproducing PHP implementation details.

Current implementation evidence: [campaign checkpoints](campaign-slice.md) and [column ledger](evidence/legacy-field-parity.csv). These explicitly separate read coverage, immutable raw preservation and remaining write/calculation/workflow acceptance. `rowStatus` means soft deletion, independent of business `status`.

Purchase and all financial history are explicit replacement blockers. Preserve agency/client board histories, company parent scope, planner purchase context, financial versions/adjustments/exports and immutable documents. Analytics improvements must retain facts and expose metric rules and source drill-through. See [source findings and acceptance](financial-history.md).

User reference acceptance: newer ActivityFeed/Workstream UI and notification popover should carry over their rich event context, images/documents, optional lazy maps, status/reasons, date grouping, filters/preferences, unread state, mark-read and authorized Open/share behavior. Campaign immutable field change history is separate. See [UI patterns](../ui-patterns.md) and [campaign markets](campaign-markets.md).
