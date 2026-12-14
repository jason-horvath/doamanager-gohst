# Planner availability diagnostics and discovery

Implemented December 13, 2026. This is the next connected increment of the routed AI Planner. It preserves genuine availability and current-inventory discovery as a read workflow, with separately requested fresh planning and the existing audited selection commands. It does not create theoretical availability.

## Original behavior and deliberate corrections

Trace the PHP `aiPlannerSummaryAvailabilityDiagnosticBoards`, `aiPlannerSummaryAppendAvailableVendorContextRows`, `aiPlannerSummaryBig3CompanyIds`, `aiPlannerSummaryBig3ReferenceBoards`, `realDropped` and `CampaignPlannerAgent` exclusion constants. The isolated original-code characterization preserves all fourteen core company IDs/aliases and the three regional brand-name prefixes for Clear Channel, Lamar and Outfront. Prefixes are trimmed and case-insensitive. They are a reference flag independent of response status.

Native-over-imported, then latest-within-origin quote precedence remains shared with Media. An older imported Yes cannot win over a later native decline. Imported hidden flags and exact `ai_generated` source draft markers remain separate facts; legitimate native vendor text is not treated as an AI marker. Source prices, production/installation, spots, dates and forced-production flags remain exact. Missing quotes have no fabricated zero-price response. Missing coordinates do not erase direct campaign-response or captured baseline context.

A native whole-RFP vendor decline takes primary status even if an earlier board quote said Yes. The original board-response category and price remain visible for historical context. This closes a gap in which a stale per-board Yes could otherwise enter a new automatic plan. An available vendor response means the rate/date response checks passed; it does not promise all targeting, budget or allocation rules passed.

## Connected staff workflow

Open **Availability diagnostics and discovery** on a completed or archived completed run. Its context uses that run's captured anchors, flight and targeting intent, while its inventory and quotes come from the current published source/native projection. Capture, observation time and content fingerprint are shown. Changed campaign dates produce an explicit warning. Archived run evidence is never rewritten.

Summary cards, a segmented status bar and an accessible legend show complete counts for these mutually exclusive primary categories:

- No current response.
- Board declined.
- Vendor declined the whole RFP.
- Hidden response.
- AI-generated draft only.
- Unusable price.
- Captured flight dates not covered.
- Other/unanswered response.
- Available vendor response.

Big 3 reference totals overlap these categories and are labelled accordingly. Metric/legend actions drill into detail filters. Anchor/radius, market and vendor define the complete scope. Status/reference/basic-scope/search/sort filters affect details without changing the full-scope denominator. Details paginate forty boards with stable ID tie-breaking. Scope includes active visible inventory within the chosen anchor radius, plus current campaign responses and frozen candidate/baseline IDs outside that radius. All branches retain current active inventory and vendor requirements.

Cards show quote origin/identity and exact terms, individual board versus RFP status, requested-market/format flags, blacklist/excluded-location context, captured eligible/blocked reasons, baseline presence and material changes since capture. Generic audience explicitly distinguishes TAB/Geopath 18+, DEC ×28 estimates and unknown observations. Facing/read and location are shown; private thumbnails load within the bounded card scroller and open the shared viewer.

Inventory, Media, RFP requests and vendor-response coverage remain connected. Nearby comparison accepts a discovery-only/reference board only after validating its exact authorized scope and fingerprint, then uses the existing current-inventory checker. The optional page map distinguishes response categories and references, includes selected captured anchors, supports hover/focus/fit/clear, handles the date line and labels its polar display limit. It explicitly represents only the forty-row detail page.

There are no direct check/add actions for discovery references or uncaptured rows. A frozen eligible nonreference row can open its existing captured card for normal review. That action does not automatically check it. **Review fresh planning inputs** retains checked state and copies a valid requested market into inputs, without submitting a run or calling a provider. Discovery in an unrequested market links to explicit campaign market editing instead of silently expanding planning intent. Current quote/scope changes require a fresh capture and the normal reviewed Apply flow.

## Service and access contracts

Controller-owned web and `/api/v1` routes share the same staff service and repository:

- `GET /campaigns/{id}/planner/runs/{runID}/discovery`
- `GET /campaigns/{id}/planner/runs/{runID}/discovery/nearby`

Validate status/reference/context/sort enums, positive campaign/run identities, radius 0.1–150 miles, selected anchor, market/vendor, bounded search, page and optional content fingerprint. Scoped nearby requires the fingerprint, positive focus board, independent nearby radius 0.1–25 miles and limit 1–50. Staff role/current-account/campaign/run checks precede inventory access. Foreign or unknown runs/boards, unfinished runs, unavailable scope and changed content fail explicitly. Current run ownership is not substituted for staff browsing policy, and arbitrary board IDs never become captured members.

One repeatable-read transaction snapshots authorized run metadata, compact captured quote evidence, current source identity, narrow inventory/response rows, complete counts and the requested page. Only safe DTO fields are returned; raw source JSON, private notes, features and provider payloads are not exposed. Source/import lookup versions and native revision/quote facts enter the content hash. A changed projection rejects continuation with a conflict and requires explicit refresh. Discovery/nearby reads write no availability, Media, reviews, receipts or provider calls. There is no new mutable discovery entity: existing immutable run creator/time, revisioned personal review and user/reason/before-after Media audit remain authoritative.

All planning engines independently reject hidden/generated/reference and whole-RFP-declined inputs. Exclusions happen before the 2,000-candidate capture cap and again in domain eligibility. These facts enter candidate fingerprints; Apply rebuilds and compares current inputs. `planner.QuotePolicyVersion` is 2. Older queued/failed/cancelled immutable captures need a fresh run rather than a retry that lacks the required facts. Completed older runs remain inspectable; current Apply guards still apply.

## Performance boundaries

The partial GiST `planner_inventory_nearby` index supplies geodesic scope IDs. Overlapping anchors are deduplicated. Market/vendor filters apply before the bound. Already-qualified spatial IDs are unioned with separately authorized direct-response/captured IDs, avoiding a second inventory/vendor join over the whole spatial set. More than 20,000 distinct boards returns a narrowing requirement before scalar metadata, distances, hash construction or photo detail. Counts never silently truncate. Up to 75 anchors may be inspected together; larger captures start at the first anchor with a warning and require a chosen anchor for further areas. No per-board/per-anchor database or provider loop is used.

Only the bounded ID set receives a narrow scalar projection. Full raw source detail/audience/photo resolution is one forty-ID page batch shared with nearby comparison. Query context is cancellable, with a 25-second repository deadline and periodic cancellation checks during bounded in-process distance/filter work. Client requests cancel superseded searches and reject stale run/page/map results. Photos, map code and the page-only TypeScript discovery chunk load on demand. No discovery inspection sends a paid AI request.

Migration `2026_12_13_100000_quote_flag_projection.sql` adds an immutable parallel-safe native submission flag projection. Shared quote reads now construct forced-production flags once per submission, replacing the previous per-line full JSON scan. Existing flag semantics and duplicate-unit rejection are checked against the original expression. This changes no quote prices or stored submission evidence.

## Verification and remaining scope

[Verification evidence](evidence/planner-discovery-verification.json) records current-source characterization, guarded PostgreSQL race tests, production browser checks, actual imported-data query samples and a separate isolated submission-expression benchmark. Private fixtures, query plans and screenshots stay under ignored `tmp/`. Main preview checks read business data; mutation tests create and drop guarded disposable databases. Gemini uses a local HTTP fixture; the existing trained Signal service is reused without retraining, promotion or paid Google calls.

Coverage includes all response states, request-wide versus board-level declines, latest/native precedence, hidden/generated/reference capture safety, exact scope counts and facets, no-coordinate/context inventory, exclusions/formats, overlapping anchors/date line, the 20,000-board guard, current/frozen changes and stale Apply, actor/campaign/archive boundaries, no-write assertions, lazy photos/maps, mobile containment, preserved checks and connected fresh-input/card/nearby flows.

Theoretical/generated-availability creation, open-quota/budget-filling modes, additional original filter/sort variants, native training/export/model-quality management and closer archived-run boundary-map coupling remain separate parity gates. This increment closes current availability diagnostics and reference discovery without claiming complete Planner or application parity.

To reproduce the isolated workflow use `npm run build`, then `DOA_PLANNER_EXPLAIN=1 python3 scripts/verify_planner.py`. The optional explain flag records a private synthetic scope plan after measuring the actual guard request. Original helper characterization uses `DOA_PHP_FEATURE_ORACLE=1 go test ./app/planner -run 'TestOriginal(ReferencePolicy|NearbyAudience|CoverageSetArithmetic|SignalFeatureVectors)$' -count=1 -v`. Read-only imported query samples and the separate synthetic flag expression are reproducible with `python3 scripts/measure_planner_discovery.py --campaign-id <imported-campaign-id>` against the local Docker database. Aggregate results and private plans go to ignored `tmp/planner-discovery-qa/`; no provider or planning command runs.

Final local measurements: three-trial stage medians total 96.888 ms for 1154 boards, 184.551 ms for 2743 boards, 114.001 ms for 696 boards. These warm-cache SQL execution samples exclude HTTP/rendering and are not production load guarantees. The actual 20,001-board guard service call returned its narrowing error in 250.961 ms before detail projection. The independent synthetic 1,000-line flag expression measured 140.824 ms versus 4.567 ms median; the 30.84× ratio applies only to that expression. All seven Planner/settings browser cases, the guarded race workflow, all Go tests/vet, four original helper oracles and strict TypeScript/Vite build passed. Main preview source remains snapshot 7 with zero QA planner/review/provider records; Go and Vite are ready.
