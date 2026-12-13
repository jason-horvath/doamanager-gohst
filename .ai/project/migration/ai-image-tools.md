# AI image tools: parity and migration contract

These are required DOA features, not optional enhancements. This inventory was checked against legacy `api/billboard_images.php`, `core/BillboardImage/ImageWorkflow.php`, `core/BillboardImage/PopImageHistory.php`, `core/AI/Image/GeminiImageEditorClient.php` and `includes/billboard_image_editor_modal.php`. No provider requests were made during this review. Inventory image/specification repair and its optional preview adapters are now implemented in Go; see [campaign-image-repair.md](campaign-image-repair.md) for the exact acceptance scope, source history and live provider/asset gates. POP enhancement/version evidence remains separately pending. This document continues to define the complete inventory-plus-POP migration contract.

## Preserve the complete workflow

| Existing capability | Behavior to carry forward |
| --- | --- |
| Source selection | Vendor photo, current/edited inventory document, Street View snapshot, and campaign POP document; preserve the owning inventory/campaign relationship |
| Python analyze/score | Image metrics, quality class, model version, detections, suggested regions and scores; record suggestions separately from human-confirmed detections |
| Human review | Usability, edit-needed flags, rating and vehicle presence; reviewer and timestamp; associated image reports and approval queues |
| Gemini badge cleanup | Remove vendor badges, independently or combined with remastering |
| Gemini remaster | Improve the selected image while retaining its source and original bytes |
| Sales inventory enhancement | Preserve side-by-side face choice, traffic setting, framing, panel regions and generic-ad options |
| POP enhancement | Preserve wide-angle straightening and optional campaign creative reference; treat proof images as campaign evidence with identifiable edit history |
| Manual tools | Preserve crop/clone and other editor recipe operations, preview and explicit save; Python render and browser-rendered image fallback are existing paths |
| Save inventory image | New document plus source/result link, recipe, AI suggestions, user confirmation, actor and time; set current image, clear pending/vendor image and reset approval flags; refresh dependent billboard outputs |
| Save POP image | Validate POP/document ownership and expected revision; retain prior file snapshots; update current version without losing history |
| POP version history | View current and historical bytes, restore a chosen version with revision checks; historical versions are assets to migrate |
| Street View support | Metadata and snapshot workflow, with configured credentials kept server-side and attributable source metadata |

Legacy persistence includes `billboard_image_review`, `billboard_image_review_flag`, `billboard_image_ai_score`, `billboard_image_detection`, `billboard_image_edit` and `pop_image_edit`, plus document/lookup, inventory and POP references. Confirm deployed schema and actual referenced bytes in the export manifest; a current `document` row alone does not enumerate every historic image.

The existing inventory save writes files, document links, inventory state, review/detection records and edit history across multiple calls. The replacement must make the database changes transactional and treat object storage as a separate, recoverable operation. Preserve business side effects deliberately instead of copying that call sequence.

## New service boundary

`ImageService` owns resource authorization, source/version resolution, review, preview jobs, save and restore. UI and API call the same commands. `GeminiImageEditor` and `SignalImageClient` are typed adapters; they do not update inventory or POP records. Keep the Python image service unless measured results justify replacing its processing libraries.

Store immutable originals and edited outputs as private GCS objects, with object generation/checksum, MIME type, byte length and source links. Use relational asset/version, edit and review records; JSONB is appropriate for versioned recipes, detections and provider metadata, not ownership or foreign keys. Keep current-version pointers and typed approval state. A restore changes the current pointer and appends an audit event; it must not overwrite historical bytes.

Preview/generation is a bounded job with cancellation, provider/model/prompt version, options, input version, output asset, cost/latency and safe failure details. Commit remains an explicit user action. Use optimistic revision checks and a transaction when saving/restoring, with an outbox for output regeneration/activity events. GCS staging/orphan cleanup must never remove a referenced original or historical version.

Do not accept an arbitrary remote URL or document ID as sufficient authorization. Resolve assets from the authorized inventory/POP record, validate decoded content and size/pixel bounds, and give Python bounded inputs or short-lived access to exact approved objects. Recheck campaign/company permissions at save and when serving version bytes. Provider errors must leave the current image unchanged and explain retry/manual options without silently claiming an edit succeeded.

## Acceptance cases

- Every action and option above remains available through the routed Tailwind workspace and shared API service.
- Gemini and Python unavailability, quota limits, policy refusals, invalid/empty images, cancelled jobs and render fallback preserve existing images and expose a useful result.
- A new inventory image updates the intended inventory face, approval state, reports and regenerated outputs exactly once.
- POP save/restore rejects a stale revision and mismatched campaign/document; viewing another company's version is denied.
- Reviews, confirmed detections, recipes, source/result relations, scores and originals survive export/import; current and historical images are readable from GCS with verified checksums.
- Refreshing, retrying or submitting twice does not duplicate commits or lose history. Restoring a historical POP image remains reversible.
- Only image-workspace pages load the editor's TypeScript and its dependencies; ordinary campaign pages do not download the editor bundle.

Related: [AI services and interface](ai-and-ui.md), [asset migration](assets-and-gcp.md), [data export/import](data-export-and-import.md), [feature ledger](features.md).
