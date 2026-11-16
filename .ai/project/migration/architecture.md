# Shared application architecture, routes, and UI

Status: proposed. Follow `.ai/framework/` contracts; application rules below belong under `app/`, `views/`, `assets/`, and `database/`.

## One source of business truth

```mermaid
flowchart TD
    UI[templ UI controllers] --> S[Application services and policies]
    API[Versioned API controllers] --> S
    LEGACY[Explicit legacy API adapters] --> S
    JOB[Worker handlers] --> S
    S --> R[Typed repositories and transactions]
    R --> DB[(Installation PostgreSQL database)]
    S --> O[Transactional outbox and jobs]
    O --> AD[Storage, mail and partner adapters]
    S --> Q[Shared query results and calculations]
    Q --> UI
    Q --> API
    Q --> EX[Spreadsheet and document renderers]
```

UI and API adapters may differ in transport, HTTP status, representation, or interactive presentation. They must use the same application command/query and policy. A workbook export is another representation of an authorized query result, not another source of campaign pricing SQL.

Example contract, illustrative rather than an implemented API:

```go
type CampaignService interface {
    Get(ctx context.Context, actor Actor, id CampaignID) (CampaignDetail, error)
    AddUnits(ctx context.Context, actor Actor, cmd AddCampaignUnits) (CampaignDetail, error)
    ChangeStatus(ctx context.Context, actor Actor, cmd ChangeCampaignStatus) error
}
```

`Actor` contains a trusted installation ID, identity/membership, company/plant scope, capabilities, and audit attribution. Services never trust an ownership/company/user value supplied in a form or JSON body. CLI and workers receive an explicit installation and service identity, without inventing an HTTP host or bypassing policies. Browser session data is obtained only via `session.FromContext(r.Context())`.

Use constructor injection at startup. Controllers hold dependencies; services hold repository/transaction/clock/adapter dependencies. Avoid new mutable package globals, a generic service locator, and huge universal repository/service interfaces. Small interfaces belong where consumed. Concrete implementations are appropriate until a real substitution/testing boundary exists.

Queries return typed application DTOs. Repositories issue explicit-column, parameterized SQL with context cancellation and bounded pagination. Services choose transaction boundaries and pass the transaction-scoped query object throughout the operation. A transaction callback must not accidentally call an unrelated pool connection for half its writes. See the official [Go transaction guidance](https://go.dev/doc/database/execute-transactions), [cancellation guidance](https://go.dev/doc/database/cancel-operations), and [sqlc transaction integration](https://docs.sqlc.dev/en/v1.31.1/howto/transactions.html).

Proposed persistence: retain GOHST's `database/sql` integration initially; use typed queries, optionally sqlc-generated for the new application repositories. If pgx is selected, use its `database/sql` adapter first or make a deliberate reusable framework pool change. Do not bolt a second unmanaged connection pool onto every feature. The existing generic reflection model is not a suitable home for complex campaign queries/transactions.

Pure calculation/state-policy packages live under `app/`, separate from HTTP and persistence. Return typed validation, forbidden, missing, conflict, and infrastructure errors. UI maps validation to reusable field components/flash; API maps the same errors to documented JSON. Do not put `http.ResponseWriter`, templ components, or session mutation into domain services.

Suggested shape:

```text
app/
  controllers/             # AppController-embedded UI/API feature controllers
  routes/                  # Mount points and outer composition
  services/{campaigns,inventory,crm,contracts,exports,...}/
  repositories/postgres/   # Typed queries and transaction adapters
  models/                  # Domain/value types and typed query results
  policies/                # Installation, organization, resource permissions
  middleware/              # Application-specific identity/scope resolution
  integrations/            # DoMedia, QuickBooks, mail, maps, AI, playback, etc.
  jobs/                    # Job handlers, outbox delivery, schedules
  config/                  # Installation settings and explicit feature flags
views/{pages,layouts,partials,components}/
assets/js/{pages,components,lib}/
database/{migrations,seeds,queries}/
cmd/{web,worker,migrate,importlegacy}/
```

Shared calculation functions may be used by several services. A service must not become a new `Proposal.php` containing every concern.

## Installation and organization isolation

Initial recommendation: separate PostgreSQL databases for DOA and IDON, running the same target schema migrations and code. Resolve an exact, normalized allowlisted host to an immutable installation definition at the request boundary. Explicitly configure `doamanager.com`, `idon.doamanager.com`, approved aliases, and local hosts. Reject unknown hosts. Trust forwarded host/protocol only from the configured reverse proxy.

Each installation owns its database credentials, branding, legal/document settings, integration credentials, object-storage prefix, feature flags, and session namespace. Use host-only cookies; bind session/actor data to the installation. External API credentials also resolve to an installation and organization scope. CLI jobs require `--installation`, not host heuristics.

Within an installation, memberships and company/agency/plant policies remain necessary. `userCompanyId`, `companyId`, `agencyId`, `plantId`, and `teamId` do not mean the same thing. Inventory vendor ownership is not automatically application tenant ownership. Trace these meanings before creating schema keys or policy predicates.

The [external identity plan](identity.md) governs account/contact separation and explicit company context. Use `/portal/companies/{companyID}/...` for scoped work so a session company preference cannot redirect another tab's writes. The shorter portal routes below describe feature families; canonical company work URLs carry that scope.

Preserve multi-company contact switching as an authenticated membership selection. Equal email strings are not sufficient authorization. Staff impersonation/support access, if required, needs explicit capabilities, an audited reason, visible session state, and restricted duration.

A later shared tenant database is a separate decision. PostgreSQL [row security](https://www.postgresql.org/docs/current/ddl-rowsecurity.html) can provide defense in depth, but requires scoped connection state, a non-owner/non-bypass runtime role, and isolation tests. Separate installation databases do not require an RLS rollout just to begin migration.

## Controller-owned routing

Every application controller embeds `AppController`, which embeds the framework `BaseController`. Each feature controller defines methods and middleware in `RegisterRoutes() http.Handler`. `app/routes/routes.go` composes mount points; `internal/routes.RegisterRouter()` retains outer recovery.

Example route families:

| Surface | Routes |
| --- | --- |
| Staff | `/dashboard`, `/campaigns`, `/campaigns/{campaignID}`, `/campaigns/{campaignID}/flights`, `/campaigns/{campaignID}/availability`, `/campaigns/{campaignID}/contracts`, `/campaigns/{campaignID}/exports` |
| Inventory/CRM | `/inventory`, `/inventory/{unitID}`, `/companies/{companyID}`, `/contacts`, `/locations`, `/location-lists`, `/maps` |
| Operations | `/campaigns/{campaignID}/creative`, `/campaigns/{campaignID}/pop`, `/play-logs`, `/billing`, `/reports/{reportKey}` |
| Vendor portal | `/portal`, `/portal/company`, `/portal/contacts`, `/portal/inventory`, `/portal/campaigns/{campaignID}/rfp`, `/portal/campaigns/{campaignID}/holds`, `/portal/insertion-orders/{orderID}`, `/portal/campaigns/{campaignID}/pop`, `/portal/campaigns/{campaignID}/play-logs` |
| Agency access | `/agency/campaigns`, `/agency/campaigns/{campaignID}`, `/agency/campaigns/{campaignID}/documents`, `/agency/campaigns/{campaignID}/creative` |
| External APIs | `/api/v1/campaigns`, `/api/v1/inventory`, `/api/v1/partner/campaigns`, `/api/v1/partner/plays`, `/api/v1/partner/hourly` |
| Shared links | `/share/{opaqueToken}` with explicit grant scope and expiry |

Do not create a separate duplicate campaign service for `/portal` or `/agency`. These are transport/permission-specific views over shared services. Route names and request metadata drive breadcrumbs and active navigation.

Use method-aware mux patterns: `GET /{$}` for group roots; `GET /{campaignID}` for detail; `POST /{campaignID}/holds` for a state change; PATCH/DELETE for API resource changes. After successful browser form writes, use POST/redirect/GET. Search/filter/sort/page parameters are legitimate query-string state.

Preserve old staff links with an explicit `p` value → authorized new route mapping. Preserve old portal `a` values via a separate known-key adapter. Their `p` means a proposal private key, unlike staff `p`, so never use one generic query-string translator. Unknown selectors return 404, never become filenames. Old mutation URLs require a new safe form/endpoint; do not redirect a destructive GET into an implicit write.

Legacy public/private-key URLs need a security-aware transition: issue scoped, expiring grants; map safe historical document links where required; record usage and retirement. Possession of a campaign key must not authorize all portal actions. Keep externally consumed APIs at their old URLs through explicit method/selector adapters when needed, calling the new services and preserving the agreed response contract.

## API contract preservation

Begin with [the discovered API inventory](evidence/legacy-api-inventory.csv). Add root `api.php`, direct action scripts, mapping routes, and callbacks discovered in JavaScript/partner configuration; the `/api` folder is not the whole HTTP surface.

For every operation, record consumers, credential type, resource scope, request content type/schema, response envelope, error codes, ordering, pagination, downloads, synchronous/asynchronous behavior, idempotency, and deprecation plan. Existing JSON envelope is commonly `status/success/message/data/meta`, but verify each operation rather than assuming uniformity. Preserve Postman examples as contract evidence, not credentials.

New `/api/v1` has OpenAPI with generated/shared TypeScript request/response types and consistent errors. Explicitly translate compatibility shapes. APIs return 401/403 JSON rather than HTML login redirects. Browser mutations require CSRF; bearer-authenticated integrations require scoped credentials and replay/idempotency controls appropriate to their protocol. Signed callbacks retain their verification and key rotation behavior.

Idempotency claims must be atomic and scoped by installation, credential/principal, operation and key, with a request hash. A reused key with a different payload is a conflict. Concurrent duplicates cannot both execute. Domain writes, idempotency result, audit, and outbox records commit together when applicable; external delivery still requires its own duplicate-effect strategy.

## Tailwind and TypeScript

Tailwind is the sole application styling system. No Bootstrap, jQuery UI themes, Stilearn, old vendor CSS, or custom-element stylesheet runtime. Shared templ components own repeated button, field, validation, table, dialog, status, pagination, and navigation markup. Use complete Tailwind class strings so scanning is reliable; centralize design tokens and spacing/color/type rules. Third-party interaction libraries, if needed, must support this styling requirement; evaluate map controls and editors explicitly.

Use a restrained staff shell: grouped sidebar, compact header, campaign breadcrumb and status, clear primary action, searchable/paginated tables, explicit campaign sections. Keep useful context visible without reproducing the giant summary page. Vendor/agency portals show tasks and relevant campaign data with fewer controls; make uploads, signatures, missing information, and responses workable on a phone.

Use the newer AI Planner as the main visual/interaction reference: clean full-width workspace, compact toolbars, selection metrics, linked map/list views and expandable detail. See [AI and UI direction](ai-and-ui.md). Most pages are internal work tools; optimize clarity and task completion while keeping the external portal narrower.

Server rendering and ordinary links/forms are the default. ES modules provide scoped behavior, initialized against a page/component root with `data-*` hooks. Use cleanup/AbortController for listeners, fetches and timers, especially if fragments replace elements. Full navigation eliminates most old PJAX lifecycle contamination. If fragment navigation is later added, explicit mount/unmount behavior becomes required. Web components remain an option where encapsulation has value, not a blanket requirement inherited from PHP.

Proposed Vite entries: `shell`, `inventory-list`, `inventory-detail`, `campaign-detail`, `campaign-planner`, `campaign-map`, `layout-editor`, `grid-wizard`, `portal-rfp`, `portal-pop`, `play-logs`, `email-review`. Plain pages may need only shell or no JavaScript. Dynamically import maps, image editors, large grids, and spreadsheet previews on the relevant interaction. Generate downloads on the server.

GOHST currently injects every production entry and hardcodes one development entry. Before multiple entries, extend the reusable render/asset contract to select entries per `render.Page`, while layouts still call `render.AssetsHead()`. Track the selected entry dependency graph, imported CSS and shared chunks, deduplicate tags, and keep deterministic order. Follow [Vite's backend integration manifest contract](https://vite.dev/guide/backend-integration); do not enumerate every `isEntry` on every page. Update framework docs with that deliberate reusable change. No runtime change is made by this plan.

Provisional budgets to validate on representative screens: shell JavaScript ≤15 KiB gzip; basic list/detail initial JavaScript ≤50 KiB gzip excluding explicitly invoked heavy tools. Measure total initial bytes including shared chunks and CSS, not only entry filenames. Set feature-specific budgets for maps/editor/planner after their spikes. CI verifies unrelated page modules do not load; browser coverage/network checks confirm actual behavior. Run `tsc --noEmit` because a Vite transpile alone is not type checking.

Accessibility acceptance includes keyboard navigation, visible focus, named controls, table headers, field errors, dialog focus/escape behavior, progress announcements, contrast and responsive layouts. Tailwind itself does not supply these behaviors.

## Monitored routes and jobs

Interpret monitored navigation as route observability plus explicit product activity tracking; keep them separate. Request logs capture request ID, installation, normalized route template/name, method, status, duration, bytes, safe actor identifier, and trace correlation. Use route templates rather than resource IDs as metric labels. Measure 404/403/500 rates, latency, database pool/slow queries, export failures, job queue depth/age/retries, and partner delivery outcomes.

Capture domain audit events for meaningful reads/writes/downloads/signatures with actor and resource scope; preserve user activity reporting where needed. Optional browser page-view/engagement events retain the legacy idle threshold/retention semantics only after review. Never log raw bearer tokens, cookies, private-key URL values, or full query strings containing sensitive filters/grants. Monitoring failure must not corrupt campaign writes.

Expose separate liveness/readiness checks and worker health. Configure HTTP timeouts, graceful shutdown and cancellation; workers finish/release leases within shutdown budgets. Use a bounded worker pool and per-provider concurrency/rate limits. Persist progress and leases; reclaim abandoned work. `LISTEN/NOTIFY` can wake workers, but the job table remains the durable source. Keep external calls outside long database transactions; use the outbox and idempotent adapters.

Private asset storage is Google Cloud Storage on GCP; add the missing reusable storage support before feature uploads. See [files/GCP](assets-and-gcp.md). Notification delivery follows [email delivery](email-delivery.md), including held historical imports and explicit ambiguous-send outcomes. Neither production asset migration nor mail replay is a side effect of ordinary application startup/import.
