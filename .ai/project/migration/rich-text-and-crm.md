# Rich text, billing and responsibility defaults

Implemented 2026-11-16. This increment extends the source-seeded CRM and campaign workspace; it does not complete document generation, vendor authentication or recipient routing.

## Rich-text rendering and editing

- Campaign brief fields render through `views/components.RichText` and the application HTML allowlist in `app/richtext`. Paragraphs, bold/italic/underline/strike, headings, lists, links, quotes, alignment, tables and safe typography remain formatted. Plain text keeps line breaks. Active content, event attributes, unsafe links and layout styles are removed at the rendering boundary.
- Legacy font elements/alignment are translated to safe typography; the immutable raw source remains unchanged. This is content formatting, not a second UI styling framework. All UI styling uses Tailwind.
- The reusable Tiptap editor provides labeled SVG icon controls, keyboard shortcuts, lists/indentation, headings, paragraph, formatting, links, alignment, tables/rows/columns, colors, font sizes and undo/redo. It is used for campaign briefs and company/contact internal notes.
- Only editing pages load the Vite editor entry (~142 KB gzip); read-only pages require no editor JavaScript. Each editor owns its DOM/events. A plain textarea remains available if JavaScript is unavailable.
- Untouched enhanced textareas are excluded from form submission. Opening an editor, Tiptap's initial normalization or saving an unrelated field therefore cannot rewrite historical markup. On validation/conflict, omitted fields are merged with current values while entered changes remain visible.
- `GET/POST /campaigns/{id}/brief/edit`, `PATCH /api/v1/campaigns/{id}/brief`, and `GET /campaigns/{id}/brief/history` with its API counterpart share administrator policy, revision checks, bounded inputs, sanitization and transactional audit. Deleted campaigns cannot be edited. Brief revisions are separate from legacy commercial versions.
- Canonical `campaign.briefs` retains original source content separately from current content. Snapshot seeding preserves local changes; changed source brief data for existing campaigns blocks activation pending a reviewed merge. New campaign IDs can seed new briefs. Flights, pricing, media and lifecycle commands remain outside this increment.

Embedded legacy images are not fetched/served by this increment. Their original references remain preserved and require authorized file/object mapping during asset migration; 216 source RFP briefs contain image tags. Remote tracking images, arbitrary embeds and unknown source file paths must not become automatically trusted public assets. Images in historical issued PDFs remain irreplaceable evidence.

## Billing details

Company editing now includes billing address/city/state/postal code and billing email/phone. Primary and billing addresses use independent state FKs; the old portal's billing dropdown selected the physical state. Changes use the existing company revision/audit transaction and never rewrite issued invoices, contracts or PDFs. Billing preference, invoice-number/settings/accounting rules remain separate work.

## Contact responsibilities

A catalog and 37,576 contact responsibility rows replace new business logic's dependence on differently encoded flag columns. Each row retains its original nullable integer `source_value` separately from the enabled default. The December 7 campaign trace confirms availability uses **any positive source value**, including three local value-2 rows; production/contracts/billing/programmatic use `2`; POP editor defaults follow `locationContact=2`. The separate `popContact` flag is retained as read-only legacy evidence and is not merged into POP defaults. Responsibility notes are preserved separately.

Staff can edit six responsibility defaults using the same contact revision/audit as profile changes. These assignments do not create an account, grant access, change marketing consent or rewrite selected campaign recipients. The campaign Contacts workflow now preserves `company_default_contact`/`proposal_contact`, applies per-vendor responsibility overrides separately from profile defaults and shares canonical selections with RFP publication. The availability mapping correction preserves source integers, advances affected profile revisions and skips responsibility defaults deliberately changed in canonical audit. See [implementation status](implementation-status.md) and [Contacts reconciliation](evidence/campaign-contacts-reconciliation.json). Team/plant source fields remain archived; all 708 local override rows currently have zero team/company scope, matching DOA's global override branch.

## Verification

[Aggregate evidence](evidence/rich-crm-reconciliation.json), reproducible with `scripts/verify_rich_crm_source.sql`, shows:

- 9,998 billing delivery records, zero source differences.
- 37,576 responsibility rows, zero source/mapping/note differences.
- 29,668 canonical briefs, zero source/current differences before application edits; 17,531 RFP specifics contain HTML.

`python3 scripts/verify_crm_real_data.py` copies actual linked legacy records into a disposable database, migrates all ten schema steps, runs race-enabled commands and production-mode browser mutations, then removes its DB, server and private fixtures. The tests cover independent billing edits, responsibility toggles, rich HTML saves, no-op/unrelated saves, shared UI/API values, stale brief/profile rejection, audit attribution, deletion/restoration and snapshot ownership. Synthetic edge-case imports and HTML active-content/style tests complement the real records. Ordinary preview browser tests only read business data and intentionally skip mutation cases.

## Provider boundaries

The user's infrastructure rule applies to every upcoming subsystem: consumer-owned interfaces isolate mail transports (including SendGrid), PDF/workbook/contract renderers, storage, map snapshots, AI and external integrations. Domain calculations, content/data selection, contracts/signatures/versioning and outbox/retry policy remain in application services. See [architecture](architecture.md), [mail delivery](email-delivery.md) and [campaign PDF/map preservation](assets-and-gcp.md). These are implementation requirements for the upcoming providers, not a claim those drivers are already built.
