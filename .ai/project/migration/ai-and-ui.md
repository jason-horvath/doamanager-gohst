# AI dependencies and Planner-led interface direction

User direction: keep every AI feature and use the newer AI Planner's layout/interaction patterns as the main UI reference. Rebuild the patterns using templ, Tailwind and scoped TypeScript rather than copying its mixed PHP/CSS/JavaScript implementation.

The [AI image-tool parity contract](ai-image-tools.md) separately inventories analysis/scoring, Gemini cleanup/remastering, sales enhancement, POP editing/history/restore, manual tools and their asset/database side effects. These are required migration features, not just provider integrations.

## What was verified from source

`summaryProposal_aiPlanner.php` is a full-viewport modal workspace: white surface, restrained slate/blue colors, compact actions, expandable planning inputs, plan-history tabs, selection metrics, contextual help, comparison detail, and a split map/inventory review. It exposes distinct actions to add checked units and to synchronize the entire selected plan, preserving removed association history. It is approximately 480 KB of mixed server/UI code; use its product behavior and visual hierarchy, not its file boundaries.

Carry these patterns into the new application:

- A focused full-width work area with a clear title/context/action toolbar.
- Persistent selection counts, total cost, impressions and CPM while reviewing inventory.
- Structured parameter inputs with advanced options hidden until needed.
- Linked map/list selection, understandable statuses and scoped detail panels.
- Plan versions/comparison and explanations available on demand.
- Explicit run/progress/error states and clear separation between preview, add-only and replace-plan actions.
- Reusable help, field, metric, status, disclosure, dialog and results-table components.

The new planner should have a deep-linkable `/campaigns/{campaignID}/planner` workspace, with an optional drawer entry from a campaign. Full-viewport content need not remain a giant modal attached to `document.body`. UI acceptance requires rendered review against representative Planner screenshots/walkthroughs; this audit inspected source, not a live running UI session.

## Dependency boundaries

| Dependency | Current evidence | Target treatment |
| --- | --- | --- |
| Deterministic planner | `CampaignPlannerAgent`, availability/impressions tools, `QuotaSolver`, `DispersionEnforcer` | Port selection rules, candidate construction, constraints and calculations into Go services/pure functions with fixtures |
| Local Python ranking | `core/AI/Signal/BoardRankerClient.php` → `DOA_SIGNAL_URL`, default `http://doa-signal:8091/rank/boards` | Explicit typed HTTP adapter, contract/versioned feature schema; preserve advisory scoring and model provenance |
| Python image tools | `ImageClient.php` → `/images/analyze`, `/images/score`, `/images/render` | Preserve bounded image request/response/provenance; integrate private GCS assets safely |
| Gemini | `GeminiProvider`, ranker, grid mapping, description, image edit and intake-specific clients | Separate task adapters and prompt/output versions, configured credentials/models/fallbacks and cost tracking |
| Vertex AI | `VertexAiProvider`, token provider, context cache/embedding | Preserve authentication/runtime behavior with managed credentials and concurrency-safe token caches |
| Other providers | OpenAI, Anthropic, Ollama/OpenAI-compatible adapters | Inventory actual usage and preserve supported configuration; avoid silently dropping provider modes |
| Retrieval/training | Attachment/schema/tools, embedding state, Qdrant config, AI exports and signal training scripts | Preserve source pointers and retrieval scope; inventory deployed collections/models; don't assume planned docs equal implemented modules |

The sibling `/Users/jasonhorvath/LocalDev/DOA/doa-signal` repository was inspected read-only. It contains FastAPI routes, Pydantic request/response schemas, LightGBM ranking/fallback logic, image processing, model artifacts/configuration and training/export scripts. The service was stopped during the audit; no inference calls, paid provider calls or training were run.

`/rank/boards` receives `proposalId`, `modelKey`, candidate IDs/availability IDs, features/metadata, optional selection count and diversity settings. It returns model version, ranked/selected lists, scores/display scores, ranks and feature explanations. Go must verify every returned ID against the authorized input candidate set and rerun final business constraints at commit time. Python output cannot authorize resource access or create bookings.

The ranker inference endpoint uses caller-supplied candidate features; the training scripts separately connect to MySQL via PyMySQL, including cross-schema geography queries. A PostgreSQL cutover therefore needs a **training/export migration**, not just a replacement base URL. Prefer versioned, authorized feature/outcome dataset exports produced by the Go application for training. If direct analytical database access remains necessary, give it a scoped read-only projection/role and port SQL/types explicitly. Prevent Python training from becoming a second implementation of campaign pricing or permissions.

Python is an intentional inference/image-processing dependency unless a measured reason supports porting it. "Go application" does not require rewriting LightGBM or image libraries. Production GCP hosting must provide a reachable internal service URL; `localhost` inside the Go process/container will not reach a different container or machine.

## Uniform planner service flow

`PlannerService.Prepare` authorizes campaign access and resolves a consistent input revision. Candidate/availability/targeting/price/geometry services supply typed facts. The solver enforces budget/quotas/spots/dispersion/eligibility. Optional Python/Gemini ranking adds advice from a closed candidate set. A versioned plan run stores criteria, feature/schema versions, model/prompt versions, selected/rejected IDs, explanations and diagnostics.

UI and API call the same `Run`, `Explain`, `AddSelection` and `ReplaceSelection` commands. Replace-plan must be one explicit transactional business operation with revision/conflict checks; do not add selected rows and then remove others in a separate unprotected step. Re-evaluate dates, availability, quote versions, capacity and permissions when committing a stale preview. Preserve add-only vs synchronize semantics and historical removal records.

Run long work as jobs. Persist progress/cancellation and use per-provider timeouts/concurrency/rate limits, bounded retry and a documented fallback. An unavailable optional scorer may return a clearly identified deterministic result; it must not fabricate scores or silently claim the requested provider ran. Record latency, model/cost/fallback metadata and safe failures without logging credentials or sensitive attachments wholesale.

Keep guarded NL reporting on curated authorized views and a read-only role with statement/row limits. Generated SQL/text/tool output is untrusted. Preserve human approval for intake actions, Grid Wizard mappings where required, and any campaign write. Browser TypeScript never receives provider secrets or connects directly to private AI services.

## Required AI parity cases

Characterize solver-only, Python score, Gemini rank and combined modes; strict/relaxed geography and ZIP boundary targeting; market/media/vendor exclusions and historic purchases; generated-availability test mode; different flight periods/spots; small/zero/missing budgets/audience; stale/cancelled runs; unknown/duplicate returned IDs; provider failure/fallback; add vs replace vs remove-invalid; plan history/chat/attachment workflows; image edit originals/history; intake review; mapping/alias learning; cost/audit and training outcome resolution.

The end-to-end acceptance result is a reproducible plan whose facts and committed state agree with campaign UI/API/exports, not merely a visually similar screen or a successful model response.
