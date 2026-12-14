# Single-installation integration settings

User direction, December 12, 2026: provide an admin settings screen for Gemini, Signal, Google Maps and related configuration; reject the old HTTP-host-based settings/database selector. This installation is single tenant. No host name selects a settings row, a database or provider credentials.

## Implemented

`/admin/integrations` and `/api/v1/admin/integrations` use the normal staff controller/service/repository contract. One constrained singleton row holds non-secret settings, one encrypted secret bundle and a revision. The settings are application-owned, not framework code. Consumer adapters resolve values through a narrow server-side interface; browsers never call the private Signal service directly.

Current catalog:

| Field | Deployment override | Consumer |
| --- | --- | --- |
| Signal URL | `DOA_SIGNAL_URL` | Planner and native Signal image tools (feature-specific `IMAGE_SIGNAL_URL` remains explicit) |
| Signal model key | `DOA_SIGNAL_MODEL_KEY` | Requested ranker model key; the Python service controls actual active weights |
| Gemini model/key | `DOA_GEMINI_MODEL`, `DOA_GEMINI_API_KEY` | Native planner reranking/dual-engine comparison and image workflows; explicit `IMAGE_GEMINI_*` image overrides remain in force |
| Gemini fallback models | `DOA_GEMINI_FALLBACK_MODELS` | Up to two ordered planner fallback model IDs, only after explicit transient HTTP failure |
| Static maps key | `CAMPAIGN_STATIC_MAP_KEY` | Existing campaign PDF and export map adapter |
| Browser maps key | `GOOGLE_MAPS_BROWSER_KEY` | Stored for a future Google browser-map adapter; current interactive maps use OSM |
| Places key | `GOOGLE_MAPS_PLACES_KEY` | Stored for native Places integration; saving does not initiate a request |
| Street View key | `IMAGE_STREETVIEW_KEY` | Existing native Street View image-preview adapter |

Settings resolve explicit nonempty deployment overrides first, then a present database value (including an explicit empty URL to disable a service), then a documented default. Development defaults to the existing local Signal service at `http://127.0.0.1:8091`; the default requested model key is `board-ranker-v1`. Overrides are labelled and read-only in the screen. Credential values are never imported implicitly from PHP or another database.

The UI shows only configured/not-configured flags for saved secrets. Blank password fields keep existing keys; a separate checkbox explicitly clears a key. Saves use a revision, HMAC request fingerprint, actor-scoped idempotency receipt and an atomic transaction. No-op saves do not invent a settings revision. Receipts identify the changed setting names and actor without storing their secret values; shared before/after auditing redacts ciphertext. Environment overrides cannot be cleared through the form. The linked command history includes field-name changes, while the ordinary record history also retains the settings revision/ciphertext-change event.

## Encryption and deployment

AES-256-GCM uses a fresh cryptographic nonce and fixed application/schema associated data. A key identifier detects the wrong deployment key; authentication failure fails closed. The master key is never stored in PostgreSQL or returned by an endpoint.

Production sets `APP_SETTINGS_ENCRYPTION_KEY` to a stable base64-encoded 32-byte key through deployment secrets. Back up and rotate it deliberately with the encrypted database; losing it requires restoring the correct key before existing credentials can be changed. Development creates/reuses ignored `.local/integration-settings.key` with mode 0600 when no explicit key is supplied. Ordinary terminal/Codex restarts retain that key. Production does not silently generate a replacement. Missing encryption setup disables saves with a deployment instruction; explicit environment-only integrations can still resolve without a stored secret bundle.

Server calls resolve current settings for new operations without requiring a restart. Existing queued/frozen planner inputs retain their candidate data; the actual provider model version is captured when scoring occurs. Changing a requested model key does not train, promote or pin a Python model artifact. Saving a credential does not issue mail, call Gemini, request paid maps, train a model or change proposal selections.

## Future tenant scope

Multi-tenancy is intentionally not implemented by this screen. If added, a trusted host/domain mapping can resolve an immutable tenant ID at the request boundary. Carry that ID in request context and durable jobs; authorize membership; scope repositories, settings, storage, caches, encryption associated data and audit to that ID. Resolve provider configuration from that scope. Do not mutate global configuration or construct database names/connection strings from untrusted `Host` values. This preserves the option of shared tables with scoped policies or managed per-tenant pools without importing the PHP selector pattern.

## Verification

Vault round-trip/tamper/wrong-key/non-reused-nonce/private-file tests; disposable PostgreSQL revision/no-op/replay/blank/clear/override tests; audit and API plaintext-leak checks; staff/vendor authorization; browser CSRF/stale-save/masked-field/clear flows and identical settings across different request host headers. `scripts/verify_planner.py` exercises the settings and Signal workflow in isolated databases. Shared record-accountability verification classifies both new relations. Gemini/Google live provider delivery is not claimed by configuration tests.


## Planner Gemini adapter — December 13, 2026

Saved Gemini key/model now enable the Planner's Gemini-only and Signal+Gemini modes. Saving settings itself makes no paid call. The planner worker resolves the current server-side configuration at execution and records the actual used model/version and allowed fallback attempts. Model IDs are validated; keys remain masked and encrypted. `DOA_GEMINI_BASE_URL` is a trusted deployment-only endpoint override for controlled environments/tests, never a host-derived setting or browser input. Production defaults to Google's generate-content endpoint. Gemini wire fixtures and failure handling are verified; no paid Google request was made. See [detailed engine/allocation behavior](proposal-planner.md#gemini-reranking-dual-engine-comparison-and-advanced-allocations--december-13-2026).
