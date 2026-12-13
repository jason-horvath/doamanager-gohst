# Campaign documents and database-driven spreadsheets

Exports are first-class business workflows. Staff pages, APIs, document jobs and workbook jobs must use shared authorized query/calculation services.

## What exists

- `createSpreadsheet.php` edits column order/selection, saved layouts and campaign-specific headings, then calls `ProposalSpreadsheet::createProposalSpreadsheet()`.
- `includes/class/class.proposalSpreadSheet.php` reads `lu_spreadsheet_order`, `proposal_spreadsheet` and `proposalCustomFields`. It includes fallback selection by campaign, previous campaign/contact/client/agency/team/default paths, depending on installation mode. Some read paths create/copy layouts as a side effect.
- `lu_spreadsheet_order` supplies field keys/display names, groups, types/formatters, required/agency rules, suggestions, widths and calculation flags. The inspected DOA catalog has 161 definitions, IDON 137; 13/14 rows respectively have nonempty `excelFormula` values. Those values are the string `true`, not stored Excel expressions: much formula logic is hardcoded in `createRow()`.
- `proposal_spreadsheet` has **167 columns**, predominantly integer column positions plus scope/name fields. There are 21,185 DOA layouts including inactive rows, 27 IDON layouts. DOA has 16 custom-heading rows; IDON has none. Six IDON campaign IDs have repeated active layout rows.
- `createProposalSpreadsheet()` handles several datasets/modes and recursive/multi-sheet output. Dynamic demographic columns expand a logical field into several workbook columns. Location/proximity data, original/current campaign selections, dates, pricing and formats need tracing beyond the layout UI.
- Grid Wizard is a separate workflow (`core/GridWizard/`, `api/grid_wizard.php`): upload/profile a destination workbook, map source fields, use deterministic/AI-assisted mappings and learned aliases, preview/export, save templates and report progress. It accepts CSV/TSV/XLSX/XLS/ODS inputs in the inspected source. This is not replaced merely by a new saved-column editor.
- `core/Contracts/SpreadsheetContractSorter.php` matches uploaded sheet rows to units and orders contract items by source spreadsheet or selected sort direction, with fallback ordering. Preserve that function separately.

PDFs span proposal map/one-sheet assembly, spec sheets, advertiser/agency contracts, vendor IOs/receipts, POP reports/affidavits, image layouts and market/report outputs. Sources include `proposal_pdfGen.php`, `proposal_popGen.php`, `proposal_campaignPDF.php`, `generateSpecSheets.php`, `template.php`, contract/IO classes and `core/OneSheet/PdfRenderer.php`. Some use mPDF; older paths use HTML-to-PostScript and Ghostscript shell assembly. There are ZIP archives and a legacy campaign PowerPoint generator too.

## Target export model

| Entity | Responsibility |
| --- | --- |
| `export_field_definition` | Stable field key, label/type/unit, allowed dataset, formatting, computation key, required/agency rules, visibility policy |
| `export_layout` / `export_layout_version` | Named layout, dataset/output type, immutable version and explicit ownership/scope |
| `export_layout_column` | Ordered field, custom heading, width/style/format options, hidden/required status; unique position within a version |
| `export_layout_assignment` | Explicit campaign/contact/agency/client/team/default selection and precedence, with installation scope |
| `export_request` / artifact | Actor, campaign/query snapshot, layout version, input hash, job/progress/status, artifact checksum, expiration/access |
| Workbook mapping templates/aliases/runs | Grid Wizard's destination-sheet structure and reusable source mapping, separate from column-list layouts |

Unpivot position-valued columns into ordered rows. Zero/null means unselected only after validating source semantics. Preserve all source field keys, custom labels, blank/spacer columns and scopes. Flag unknown keys, repeated positions, required fields missing, and repeated active layout owners. Do not discard a column because the current Go UI does not yet render it.

Document actual fallback precedence with examples for staff and agency modes; replace implicit "latest previous campaign" surprises with explicit inheritance and a preview showing the effective layout source. Migration may materialize the effective choice where needed, retaining source provenance. Any intentional change to selection rules is a reviewed behavior change. Reading a layout must not write a new one.

`ExportService` authorizes the request and obtains the effective version. `CampaignExportQuery` obtains the same campaign/unit/flight/price facts used by UI/API. A field registry maps stable keys to typed selectors/computations; a calculation specification defines formulas and dependencies. Renderers receive typed rows, not permission to execute arbitrary SQL assembled from layout rows.

## Calculations and workbook fidelity

Preserve discount percentage, per-cycle and total media costs, install/copy-change cost, production counts, total campaign/client cost, CPM, impressions, billing dates and other fees/taxes. Trace cases where a catalog flag marks a field calculated but no corresponding formula branch exists. Trace inclusive flight length: the legacy formulas subtract end/start dates in some branches while other pricing paths may count both endpoints. Do not carry a discrepancy into a new shared calculation silently.

The Go calculation definition must support both authoritative server values and equivalent spreadsheet formulas when editable Excel formulas are required. Changing column order requires formula references to follow the resolved output columns, including demographic expansion. Missing dependency columns need a defined solution (hidden dependencies, resolved values, or a validation error), not a reference to an arbitrary cell/default zero. Preserve division-by-zero and absent-audience behavior deliberately.

Golden workbooks should cover selected/missing dependencies, numeric/string IDs and leading zeros, null/zero distinctions, dates and timezone conversion, currency/decimal/percent formats, long text, widths/wrap/freeze panes, hidden columns, formulas and cached/recalculated values, multiple sheets, sorting, dynamic demographics, branding, links and filename/download behavior. Treat imported user text as text so it does not become an unintended Excel/CSV formula.

Proposed XLSX writer: Excelize behind a renderer interface. Its [stream writer](https://xuri.me/excelize/en/stream.html) supports large ordered row output; evaluate formula/template/chart/style behavior using actual fixtures before adoption. Do not assume a Go XLSX library also reads legacy XLS/ODS. Preserve currently supported input formats with an isolated conversion adapter where needed, or obtain explicit retirement approval. Conversion must not run document macros or access external links.

Large exports are jobs with status and authorized artifact download. Small CSVs may stream synchronously under explicit bounds. Snapshot the layout and query revision at request time so a queued export does not silently change when a user edits a layout or campaign. Repeated requests can reuse a matching authorized immutable artifact; do not cache solely by a human filename.

## PDF pipeline

Prefer server-owned templ document views with compiled Tailwind output and a pinned headless Chromium renderer, operated behind `DocumentRenderer`. Chromium's [headless PDF support](https://developer.chrome.com/docs/automation-and-testing/headless) provides a useful initial rendering option; prove print pagination/fonts/headers/footers/maps and operational costs in a spike. Go owns orchestration and business logic; a browser binary or Python inference service is an explicit runtime dependency, not PHP business logic retained in disguise.

Render trusted HTML/data directly or through an isolated internal document endpoint with a short-lived job grant. Do not let a caller provide an arbitrary URL for a privileged renderer to visit. Restrict renderer network/file access, pin fonts, wait for required images/maps, set deadlines and memory/concurrency limits, and surface missing-asset failures. Use argument arrays for any external PDF tool, never shell-interpolated filenames.

Signed contracts/IOs are immutable artifacts with the exact terms, line items, prices, addresses, signature events, actor, timestamps and version/checksum retained. Regenerating them from current master data is not historical preservation. Offer amended/reissued versions through the contract workflow. Ordinary proposal/POP PDF regeneration can be allowed with explicit version/provenance.

Tailwind-only applies to application and new document styling. Existing signed PDFs keep their original bytes. Print-specific page configuration may require renderer settings or a documented minimal page-rule exception; decide that in the rendering spike rather than secretly introducing a second UI CSS framework.

## Export acceptance gates

1. Every DOA legacy layout/field/custom heading maps or has an explained exception. IDON remains on its existing production application and is outside this cutover.
2. All dataset modes, expanded demographics, workbook mapping/alias flows and contract ordering have target services and fixture scenarios.
3. Server totals agree across UI, API, XLSX and PDF; intentional corrections to old calculations are documented and reviewed.
4. Representative PDFs are rendered and visually reviewed for clipping, blank pages, table breaks, legibility, maps/images and signatures. Extracted text alone is insufficient.
5. Workbook verification compares actual structure/formulas/types/formats and calculated values, not binary equality of ZIP files or only header names.
6. Upload parsing, job retries, duplicate requests, unavailable assets/converters, cancellation, artifact authorization and expiry have failure/recovery cases.
7. Existing original signed/issued documents remain accessible and are never overwritten during migration.

## Current Grid Wizard implementation

The staff six-step Grid Wizard and audited Campaign Fields editor are implemented; [workflow, source parity, workbook verification and explicit gates](proposal-grid.md). XLSX/CSV/TSV output uses frozen reviewed data and private retained jobs. XLS/ODS source reads work; styled legacy destinations require the converter. The optional private mapping gateway is explicit and cannot approve its suggestions. Original export-byte transfer, PowerPoint and other presentation layouts remain separate acceptance items.


Proposal photo ZIPs and market asset packages now have their own [business contract and verification](campaign-downloads.md). Campaign PDFs reuse the offline Chromium adapter. Production specification sheets use ReportLab vector drawing and flowing tables as an intentional document-renderer exception: it is an offline PDF adapter, with no second web CSS framework. The application UI remains Tailwind. Both adapters are replaceable application ports; no DOA logic moved into internal/.
