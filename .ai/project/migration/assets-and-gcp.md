# Existing files, Google Cloud Storage, and GCP deployment

User requirement: production runs on Google Cloud; use Google Cloud Storage going forward. Existing images, uploaded spreadsheets, PDFs and other files are migration scope, including material that cannot be regenerated. A relational database migration without these bytes is not a usable replacement.

## What exists and what remains unverified

The legacy application mixes local filesystem paths, Google Cloud Storage objects and external URLs. `Document::formatImagePath()` treats `gType=1` as a GCS object whose bucket comes from session configuration. `GoogleCloud` uploads/lists/reads objects, while `Document::upload()` writes local dated directories. POP history stores earlier document references in JSON; Play Logs stores original files in a separate configured private directory. Grid Wizard, AI attachments, contract ordering and signed-document modules have additional file references. Docker also defines a POP assets volume.

`document`, `documentlookup`, inventory image/one-sheet/spec references, contract/IO records, campaign/vendor documents, POP versions/workspace assets, email attachments, Grid Wizard runs/templates, AI attachments, playback batches and filesystem-only outputs all require inventory. Do not limit transfer to currently active `document` rows or paths currently shown by UI pages.

The local `documents/` and `download/` directories yielded no files in this audit's file listing. This does not mean production files are missing; it means local source inspection cannot verify production byte availability. No production bucket/VM enumeration or file transfer was performed. Obtain read-only production filesystem/object manifests before estimating transfer time or claiming completeness.

Exact local document metadata counts: DOA has 499,418 `gType=0` and 18,771 `gType=1` records; IDON has 1,615 `gType=0` records. DOA stored MIME labels include 305,901 PDFs, 15,536 XLSX and 4,181 legacy Excel records. These are document rows/labels, not unique verified files or byte totals. Four DOA document-link rows reference absent document rows. Reconcile these separately from filesystem/object existence.

## Preserve versus regenerate

| Class | Required treatment |
| --- | --- |
| Signed contracts/IOs, approvals, receipts and issued financial records | Preserve original bytes, signature/audit/version identity and access links; never replace with current-template regeneration |
| Original inventory/vendor/POP images and edited historical versions | Preserve originals and each referenced version/provenance; new thumbnails/renditions are derived children |
| Uploaded XLS/XLSX/CSV/TSV/ODS, vendor grids, intake/email attachments, play logs | Preserve raw source plus mapping/normalization/review results; parsed rows do not replace original evidence |
| Creative/media assets, printer/spec artwork, customer/vendor documents | Preserve files and commercial/context associations; don't assume a source system can re-export them |
| Proposal PDFs, spec sheets, map images, workbooks and archives | Preserve historically issued artifacts by default; mark reproducible only after proving inputs/template/layout/assets/version are retained |
| Thumbnails, previews and transient scratch outputs | May be rebuilt/expired only after classification and successful regeneration checks; no blanket deletion by folder name |

Regeneration is a recovery/optimization choice after evidence review, not an excuse to omit files from the source inventory. Existing generated outputs can contain the only surviving historical presentation of changed data.

## Target asset service

`AssetService` owns upload intent/finalization, installation/resource authorization, metadata, immutable versions, historical links, and download grants. Renderers/importers/AI integrations use that same service. PostgreSQL stores asset/version relationships and metadata; GCS stores bytes. Neither an object key nor a browser-supplied URL is authorization.

Store source application, asset ID/version, bucket, object name, GCS generation, checksum algorithm/value, size, detected content type, original filename, source/import identity, creation/ownership/provenance, verification/state, and retention classification. Use immutable opaque object names such as `assets/{assetID}/{versionID}/original`; retain human filenames in metadata/download headers. Separate development/staging/production buckets and IAM. This replacement migrates DOA assets only; IDON storage remains untouched.

GCS [objects](https://cloud.google.com/storage/docs/objects) have object/generation identity; keep it to avoid confusing an overwritten object with the version referenced by a signed record. Upload/copy/update operations should use [generation preconditions](https://cloud.google.com/storage/docs/request-preconditions) for safe retries and concurrency. SHA-256 can provide an application migration checksum; use GCS CRC32C/metadata validation appropriately. Do not compare unlike checksums or assume every object has an MD5 digest.

Default documents/evidence/uploads to private access, with authorized application downloads or short-lived [V4 signed URLs](https://cloud.google.com/storage/docs/samples/storage-generate-signed-url-v4). Separate deliberately public website/marketing assets from private business files. A signed URL remains usable until its expiry; choose short lifetimes and an authenticated proxy for data requiring immediate revocation. Do not log signed query strings.

Prefer workload/service-account identity and application default credentials in GCP rather than copied long-lived JSON keys in the app repository. Grant separate web/worker/import identities only required bucket/database permissions. Select location, lifecycle, soft-delete/versioning/backup and recovery policies with the existing GCP deployment and business retention needs. No irreversible retention lock or source deletion is part of this plan.

GOHST currently has local and S3 storage adapters, no native GCS adapter. Its `FileStore` contract exposes `Store/Delete/URL` but not private reading/stat/generation/checksums/upload finalization. Add an app-agnostic GCS backend and the smallest reusable capabilities needed, documenting them in `.ai/framework/`; put business classification, ownership and legacy path mapping in `app/`. A production GCS rollout cannot be achieved by only changing `STORAGE_DRIVER` today. The current local backend must not serve private documents from `/static/` in development either.

## File migration workstream

1. **Freeze the inventory definition:** enumerate each production filesystem root, mounted volume, current bucket/object versions where retained, external URL source and related database/JSON reference. Record source server/bucket, relative path, bytes, timestamps, safe ownership/context, checksum and reference counts in a private manifest. Include inactive/historical records and discover unreferenced files separately.
2. **Resolve logical references:** map every source `(installation, source table/id/version/reference)` to an asset version. Normalize relative/absolute/encoded paths carefully without losing original spelling; distinguish case-sensitive names and symlinks. Never follow arbitrary paths/URLs from untrusted rows without approved source roots/hosts.
3. **Classify exceptions:** missing bytes, missing DB rows, conflicting versions, reused paths, different bytes under the same filename, orphan files, inaccessible external URLs, unknown bucket, and unknown retention. Expose counts; keep full details private. Critical irrecoverable artifacts block cutover until recovered or explicitly resolved.
4. **Seed GCS:** resumable/checkpointed copy with rate/concurrency bounds and generation preconditions, preserving source bytes. A controlled manifest-driven tool or Storage Transfer Service can be evaluated after source/storage access is known. Do not move/delete source files. Reusing an already-correct GCS generation may avoid a copy when access/isolation requirements permit it.
5. **Verify independently:** compare expected/copied byte counts and cryptographic/source checksums where available; validate actual objects and MIME/readability. Reconcile every DB reference to the intended generation and all exceptions. Sample representative image renders, workbook opens, PDFs, Unicode filenames, very large files, old versions and permissions. Do not count an HTTP 200 HTML error page as a recovered PDF.
6. **Register assets:** import asset metadata and resource/version links only after validated copy, or use explicit `pending → verified → available` states. Record import batches and deterministic source identities for retries. Logical duplicate references may share bytes where permitted but must keep independent ownership/history; no cross-tenant deduplication by filename.
7. **Preserve links:** authorized legacy path/document adapters look up the mapped asset and serve/redirect after policy checks. Keep required issued document/share links working through scoped grants. Do not make a private bucket public to preserve a legacy path.
8. **Catch deltas:** initial bulk copy occurs while PHP remains live. During final write freeze, rescan objects/files/references, catch replacements/new/deleted versions, transfer/verify deltas, and reconcile against the same database snapshot boundary. Filesystem modification time alone is not sufficient for overwritten or backdated files.
9. **Retain recovery:** keep the source snapshots/manifests and original files through the agreed rollback horizon. Verify a restore of database metadata plus object versions and link mapping. Source retirement and lifecycle deletion are later explicit operations after proven completeness.

GCS and PostgreSQL do not share a transaction. Upload to an immutable pending object, validate it, then commit metadata/links/outbox state. Crash recovery reconciles abandoned uploads and pending metadata; a failed database write must not expose an unattached object as a valid campaign document. Deletion is an audited retention workflow with reference checks, not a cascading consequence of deleting a contact.

## Uploads and worker files after launch

For larger uploads, an authorized service can issue a bounded upload intent/resumable URL and finalize only after verifying object identity, size/type/checksum and target scope. Treat upload URLs as credentials. Restrict CORS to approved origins; add explicit limits and inspection for dangerous/oversized workbook/PDF/image content. Small uploads may stream through Go under the same validation service.

Workers download only needed assets to bounded temporary directories, process, upload immutable results, and clean scratch data. Do not require a durable local filesystem or GCS FUSE to reproduce the old application directory tree. The Python image adapter receives approved bounded input or narrowly scoped access; clients do not receive general bucket credentials.

## GCP runtime plan

Retain GCP as the hosting platform. A proposed topology is Go web and workers, a managed PostgreSQL option with verified PostGIS support, private GCS buckets, secrets/IAM, existing or separately deployed Python signal service, and centralized logs/metrics. Redis remains optional for distributed sessions/rate limits.

Whether this runs on the existing VM/container platform, Cloud Run, GKE or another GCP service is a deployment decision after inventorying the current environment, renderer/worker resource needs and database extension/connection limits. Do not assume the production system currently uses Cloud Run or Cloud SQL. Long PDF/AI/import tasks must not depend on a short browser request or scale-to-zero in-process timer. Preserve one authoritative scheduler and explicit installation routing for workers.

Asset parity and restore evidence are independent release gates beside schema/feature parity. They must be included in the timed migration rehearsal and production go/no-go decision.

Campaign presentation PDFs must preserve board/market grouping, image selection and map overlays (including user shapes and ZIP boundaries). Treat a typed campaign presentation model, map snapshot renderer, PDF renderer and object store as separate interfaces. Preserve map inputs/shape identifiers, coordinate reference system, layer order, geographic filter semantics and image provenance with each generated document/version. Original issued PDFs remain immutable evidence. Evaluate the legacy map-data database for consolidation into this PostgreSQL instance using PostGIS after source schema/geometry coverage and coordinate/reference checks; it must not be replaced by guessed ZIP centroids or bounding boxes. Geography import/rendering/export parity remains required work before campaign PDF replacement.

Source follow-up for the campaign/map renderer boundary: `includes/class/class.mapShape.php` persists user shapes in application `map_shape` with layer ownership, geometry, bounds, actor/timestamps and independent `rowStatus`. `class.mapLayer.php` reads ZIP `geometry` from the mapping database's `zip_coord` for ZIP/specified-ZIP/target-ZIP layers. The newer `core/Geography/AreaRepository.php` uses versioned `geo_dataset`/`geo_publication`, `geo_area.shape` for full spatial operations, `display_json` for overlays and `geo_membership` for derived markets. These are distinct sources; migrating only the newer geography tables would lose saved legacy shapes/layers.

Consolidation target: a dedicated `geo` schema in the same PostgreSQL database with PostGIS, preserving raw full geometries, validated spatial columns, separate display simplifications, dataset versions/publication pointers, source provenance and rejected/import-issue rows. Preserve `zip_coord`, demographic/ethnicity/household-income data, competitor inventory and backup/history tables according to the full ledger. Do not infer an active dataset from old README counts or pick the highest version when a publication pointer is missing. The prior source inventory covers twelve DOA mapping objects; IDON findings remain separate.

Required interfaces: geography repository/spatial query service, map snapshot renderer, campaign presentation builder, PDF renderer, image/object reader and artifact store. Build a provider-neutral presentation model from canonical campaign/board/market/image/map data, freeze its inputs/version, then render/store/deliver through separate adapters. Test actual campaign grouping/order, selected board images, map viewport/projection, polygon holes/multipart boundaries, layer colors/visibility, ZIP labels/leading zeroes, geographic inclusion/exclusions, legends and document pagination against historical examples before replacing the PDF generator. Full shapes used for spatial selection must not be replaced with simplified display geometries.
