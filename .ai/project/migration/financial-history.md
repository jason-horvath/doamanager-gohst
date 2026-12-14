# Purchase history, financial history and analytics

User-confirmed hard acceptance requirement, 2026-11-16: preserve all old data in the transformed PostgreSQL database, including purchase history and every financial/history record. Improved analytics are authorized; dropping old facts or silently redefining a historical financial result is not. Current development snapshots are partial, not evidence of full migration completeness.

## Source behavior already traced

`includes/class/class.billboard.php::purchaseHistoryQuery/purchaseHistory` derives agency/client board purchase history from `billboard → proposal_billboard → proposal → company`, won campaigns (`proposal.status=2`) and selected media (`proposal_billboard.status=1`), ordered by submission date. By default it expands to parent/sibling company scope, falling back to the current company. This path has no explicit campaign/media `rowStatus` predicates and can return repeated campaign rows when source associations repeat.

`summaryProposal_aiPlanner.php::aiPlannerSummaryAnnotatePurchaseHistory` instead counts distinct won campaigns per board for exact agency/client IDs, excludes the current campaign and filters both campaign/media `rowStatus=1` and selected media. Preserve all source facts; record this scope/deletion/current-campaign/deduplication discrepancy as an explicit behavior/metric decision. Do not assume the two features have interchangeable histories. Planner purchase context must survive the conversion too.

Financial source discovery includes `billing_data`, agency billing codes, agency contracts, insertion orders/approvals/custom lines/notes/documents, proposal/vendor billing profiles, printer/content orders, `quickbooks_export`, campaign/media/flight/availability pricing and source billing views. Views are query definitions to port and validate, not a reason to omit their base records or a substitute for historical export/document evidence. Continue the complete field/API/source ledger; this list is not exhaustive. Provider credentials require a separate secrets migration and cannot be returned as business history.

## Preservation and schema contract

- Every table, source column and stored file must have a source count/checksum or equivalent reconciliation and an explicit canonical/history/archive destination. Preserve inactive/deleted rows, superseded versions, prior rates/quotes/costs, fees/commission/profit data, exports/errors, adjustment/credit evidence, source dates/IDs and issued/signed document bytes. No automatic exclusion of backup, cache, queue, older or malformed data based on names or age. Any future omission requires the user's explicit decision.
- Preserve the actual stored facts before deriving better projections. Keep source reported amounts distinct from recomputed totals. Infer neither payment, delivery, cancellation nor a zero amount from absent data. Negative credits/adjustments may be legitimate. Use exact decimal arithmetic, explicit currency/unit/rounding rules and exceptions for ambiguous text; never binary floats for monetary calculations.
- New mutable company/inventory details must not rewrite historical commercial parties, addresses, unit identity, rates or signed terms. Freeze financial/document inputs and versions; keep links to canonical parties separately from immutable historical snapshots.
- Canonical relationships use verified primary/unique keys and FKs with explicit delete behavior. Default financial/history deletion behavior is restrictive, with independent soft deletion. Index actual join/report keys and review compound uniqueness against legitimate duplicate events and versions.
- Repair legacy orphan/ambiguous relations through reviewed mappings. Retain original source references and an exception ledger; use a nullable resolved FK until the real parent is known. Do not drop children, invent a business parent, collapse same-email/company records, or guess relationships solely to satisfy constraints. Validate staged constraints after reconciliation; keep archived evidence available independently of the current working view.

## Analytics improvements

Use one authorized application query/service source for UI, API, planner context and exports. Read models/materialized summaries may improve speed, but require documented freshness/rebuild behavior and drill-through to authoritative historical rows. Measure query plans on real volumes before adding partitions or denormalized caches.

Define each metric's grain, company scope, campaign version, business statuses, deletion policy, date basis/time zone, currency, rounding and deduplication. Distinguish purchases/bookings, selected media, revenue, billings, cash/payment evidence and provider export acceptance; they are not interchangeable. Add useful comparisons/trends, attribution, dimensions and filters while retaining the original history and clearly documenting intentional fixes to legacy report bugs. Unknown/exception records remain counted and visible rather than disappearing through inner joins.

## Acceptance before replacement

1. Export/import every historical domain and all linked artifacts; reconcile counts/IDs, exact monetary fields, date/status distributions, associations, source archives and file checksums.
2. Compare actual board/agency/advertiser/vendor/campaign histories, including parent company scope, repeat purchases, multiple versions/flights, credits, inactive/deleted records, duplicates and unresolved parents. Verify the planner context independently.
3. Compare financial totals and representative historical reports/documents by campaign, company, accounting period and export batch, with explicit discrepancy explanations. The local empty/new pricing-detail table is an open source-characterization issue, not permission to fabricate historical totals.
4. Exercise new service queries, APIs, UI drill-through, exports and provider adapters using the same real source fixtures. Preserve immutable issued files where exact regeneration is impossible.
5. Complete full import/delta/rollback rehearsals and obtain business acceptance of history and analytics before retiring PHP. A raw archive alone does not complete usable purchase/financial-history parity.

## Sibling scope and invoice/payment evidence increment — 2026-12-13

[Financial reconciliation](financial-reconciliation.md) now delivers explicit one-hop sibling history, immutable preservation of all current association/billing-data/agency-code/QuickBooks-export rows, proposal/global invoice and bill evidence, exact dated reconciliation, reviewed canonical CSV uploads, reversible exclusion and actor-attributed review. [Live QuickBooks](quickbooks-live.md) adds OAuth, encrypted refreshable tokens and scoped read-only captures using the same review workflow. Actual source contains 618 archived exports and no payment ledger; missing payment evidence remains unknown. Core campaign snapshot and frozen Planner counts are preserved.

This increment does not establish complete accounting migration or authorize provider financial writes. Agency memo-template/code editing and outbound export, full original historical artifacts, provider-side credits/adjustments and reporting/delta/cutover acceptance remain separate. Live provider acceptance requires the real Intuit credentials/company authorization; automated QA uses fixtures. See [verification](evidence/financial-reconciliation-verification.json) for tested bounds and provenance.


## Billing-code and memo preparation increment — 2026-12-13

[Proposal billing preparation](billing-preparation.md) now makes the retained agency billing codes usable: explicit inherited/custom memo configuration, required columns, source/override conflicts, exact dated charge components, identifier choices, all-page copy, audited atomic changes, original evidence and checked CSV. It uses the existing billing policy and retains human business context after flight edits. Outbound invoice/bill issuance and provider delivery/recovery, company-wide agency defaults editing and broader accounting/artifact/cutover acceptance remain open. [Verification](evidence/billing-preparation-verification.json) distinguishes fixture checks, original helper comparisons and read-only main inspection.
