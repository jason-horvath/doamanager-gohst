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

## Single application and organization authorization

The current target is DOA Manager only; see [current scope](../scope.md). IDON continues on its existing production system with charting intact. Do not implement host-substring environment selection, tenant pool switching, or IDON-specific template branches in this replacement.

A configured DOA instance owns its PostgreSQL database, branding, legal/document settings, integration credentials, GCS storage and session namespace. Production ingress accepts its configured hosts. Company, agency, plant and team scopes remain explicit business authorization within DOA; their IDs are not interchangeable.

External identity follows [the identity plan](identity.md): one authenticating account can have multiple explicit company memberships, separate from contact responsibilities. Use `/portal/companies/{companyID}/...` for scoped work; equal emails or mutable session company preferences cannot authorize requests or redirect another tab's writes. Staff assistance, if required, is separately permitted and audited.

Human access has two surfaces: private staff tools and a restricted vendor portal. Vendors are the only external users; agency/advertiser/client company types remain business data, without separate logins or portals. Staff grants and vendor memberships must be explicit and cannot be inferred from matching CRM emails. Integration service identities are separate from human sessions.

## Controller-owned routing

Every application controller embeds `AppController`, which embeds the framework `BaseController`. Each feature controller defines methods and middleware in `RegisterRoutes() http.Handler`. `app/routes/routes.go` composes mount points; `internal/routes.RegisterRouter()` retains outer recovery.

Example route families:

| Surface | Routes |
| --- | --- |
| Staff | `/dashboard`, `/campaigns`, `/campaigns/{campaignID}`, `/campaigns/{campaignID}/flights`, `/campaigns/{campaignID}/availability`, `/campaigns/{campaignID}/contracts`, `/campaigns/{campaignID}/exports` |
| Inventory/CRM | `/inventory`, `/inventory/{unitID}`, `/companies/{companyID}`, `/contacts`, `/locations`, `/location-lists`, `/maps` |
| Operations | `/campaigns/{campaignID}/creative`, `/campaigns/{campaignID}/pop`, `/play-logs`, `/billing`, `/reports/{reportKey}` |
| Vendor portal | `/portal`, `/portal/company`, `/portal/contacts`, `/portal/inventory`, `/portal/campaigns/{campaignID}/rfp`, `/portal/campaigns/{campaignID}/holds`, `/portal/insertion-orders/{orderID}`, `/portal/campaigns/{campaignID}/pop`, `/portal/campaigns/{campaignID}/play-logs` |
| External APIs | `/api/v1/campaigns`, `/api/v1/inventory`, `/api/v1/partner/campaigns`, `/api/v1/partner/plays`, `/api/v1/partner/hourly` |

Do not create a separate duplicate campaign service for `/portal`. Staff and vendor pages are permission-specific views over shared services. No agency/client portal or anonymous business-data share route is planned. Route names and request metadata drive breadcrumbs and active navigation.

Use method-aware mux patterns: `GET /{$}` for group roots; `GET /{campaignID}` for detail; `POST /{campaignID}/holds` for a state change; PATCH/DELETE for API resource changes. After successful browser form writes, use POST/redirect/GET. Search/filter/sort/page parameters are legitimate query-string state.

Preserve old staff links with an explicit `p` value → authorized new route mapping. Preserve old portal `a` values via a separate known-key adapter. Their `p` means a proposal private key, unlike staff `p`, so never use one generic query-string translator. Unknown selectors return 404, never become filenames. Old mutation URLs require a new safe form/endpoint; do not redirect a destructive GET into an implicit write.

Canonical portal links use direct company/campaign/resource IDs with login and per-request service authorization. Existing company/contact/proposal keys are protected historical aliases only: resolve to an authenticated staff/vendor destination without creating identity or granting access. Invitations/recovery use purpose-specific tokens. Audit discovered public/non-vendor paths and preserve their underlying staff business/document workflow without automatically exposing anonymous access. Keep externally consumed machine APIs at their old URLs through explicit method/selector adapters when needed, calling the new services and preserving the agreed response contract.

## API contract preservation

Begin with [the discovered API inventory](evidence/legacy-api-inventory.csv). Add root `api.php`, direct action scripts, mapping routes, and callbacks discovered in JavaScript/partner configuration; the `/api` folder is not the whole HTTP surface.

For every operation, record consumers, credential type, resource scope, request content type/schema, response envelope, error codes, ordering, pagination, downloads, synchronous/asynchronous behavior, idempotency, and deprecation plan. Existing JSON envelope is commonly `status/success/message/data/meta`, but verify each operation rather than assuming uniformity. Preserve Postman examples as contract evidence, not credentials.

New `/api/v1` has OpenAPI with generated/shared TypeScript request/response types and consistent errors. Explicitly translate compatibility shapes. APIs return 401/403 JSON rather than HTML login redirects. Browser mutations require CSRF; bearer-authenticated integrations require scoped credentials and replay/idempotency controls appropriate to their protocol. Signed callbacks retain their verification and key rotation behavior.

Idempotency claims must be atomic and scoped by installation, credential/principal, operation and key, with a request hash. A reused key with a different payload is a conflict. Concurrent duplicates cannot both execute. Domain writes, idempotency result, audit, and outbox records commit together when applicable; external delivery still requires its own duplicate-effect strategy.

## Tailwind and TypeScript

Tailwind is the sole application styling system. No Bootstrap, jQuery UI themes, Stilearn, old vendor CSS, or custom-element stylesheet runtime. Shared templ components own repeated button, field, validation, table, dialog, status, pagination, and navigation markup. Use complete Tailwind class strings so scanning is reliable; centralize design tokens and spacing/color/type rules. Third-party interaction libraries, if needed, must support this styling requirement; evaluate map controls and editors explicitly.

Use a restrained staff shell: grouped sidebar, compact header, campaign breadcrumb and status, clear primary action, searchable/paginated tables, explicit campaign sections. Keep useful context visible without reproducing the giant summary page. The vendor portal shows tasks and relevant campaign data with fewer controls; make uploads, signatures, missing information, and responses workable on a phone.

Use the user's [staff shell reference](../ui-patterns.md) for persistent left navigation, expandable groups, breadcrumb header and restrained white cards on pale slate. The newer AI Planner guides focused campaign tools: clean full-width workspace, compact toolbars, selection metrics, linked map/list views and expandable detail. See [AI and UI direction](ai-and-ui.md). Most pages are internal work tools; optimize clarity and task completion while keeping the external portal narrower.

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

## Replaceable infrastructure (user-confirmed 2026-11-16)

All integral external or format-dependent operations must sit behind narrow interfaces owned by their consuming application services. Business rules and canonical data remain in those services; adapters implement delivery/rendering/provider mechanics. Apply this to mail transports, PDF rendering, spreadsheet/workbook rendering, contract document generation, object storage, AI/planner providers and accounting/integration gateways. Select adapters in startup composition/configuration rather than branching on providers in business code. Preserve provider-neutral errors and results, with optional opaque provider receipt/reference metadata at the boundary.

Contract approval, signing authority, immutable document versions and commercial calculations are domain behavior, not PDF-renderer behavior. Spreadsheet layout definitions and data selection likewise remain application-owned; workbook adapters translate the same typed document model. Separate rendering from storage and delivery. Avoid broad all-purpose driver interfaces: define only operations each consumer needs. Use fake adapters for deterministic service tests and actual historical inputs/golden outputs for adapter parity. No provider switch may silently invalidate issued-document evidence or rerender historical signed artifacts.
