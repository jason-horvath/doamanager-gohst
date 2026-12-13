# Current implementation scope

The user selected **DOA Manager only** for the replacement. Keep the existing IDON production site and its important charting workflow in place. Do not implement host-based tenant switching, IDON template conditionals, a combined identity store, or an IDON cutover in this work.

This decision supersedes the initial two-installation proposal in the migration audit. Comparative IDON source/schema findings remain useful historical evidence. Any later IDON migration requires its own scope and charting parity acceptance; it is not an implicit retirement of charting. Existing DOA charting workflows remain in DOA's feature-parity ledger.

Multi-company contacts/memberships inside DOA are still required. They are business authorization relationships, not a request to run multiple application tenants.

DOA Manager is primarily a **private staff platform**. **Vendors are the only external interactive users**. The vendor portal exposes only their authorized companies, inventory and campaign tasks. Agency/advertiser/client records, reports, contracts and delivery workflows remain business features managed by staff; they do not imply agency/client login accounts or separate portals. Keep staff provisioning controlled and vendor access invitation-based. Contact types and email recipients never grant login permissions by themselves.

Preserve existing machine-to-machine API/integration contracts with separately scoped service credentials; these are not additional categories of human portal users. Source-only agency/public/share paths remain audit evidence to classify, not authorization to build new anonymous or non-vendor access. Historical links must resolve through the appropriate staff/vendor authorization.

The public `/` index introduces this instance without business data. `/auth/login` is a dedicated sign-in page. Internal pages require staff authentication and explicit service policy; vendor accounts cannot enter staff tools. There is no public staff registration or public business-data browsing. Normal links use straightforward resource IDs; legacy keys may resolve historical links but cannot authenticate or authorize access.

Preserve all existing DOA business data, files, mail history, exports and workflows. A development database and the first UI shell are foundation work, not a completed data import or production replacement.

Legacy `rowStatus` represents **soft deletion**, separately from the business `status` column (user-confirmed). Preserve both original values. Hide soft-deleted records by default and provide explicit, permission-checked history/deleted views. Inactive, cancelled, removed or completed business states do not mean deletion. The final normalized schema must model deletion independently; retain a legacy deletion marker/provenance when an actual deletion timestamp is unknown rather than assigning import time as the deletion date.

All legacy data must be accounted for at cutover: every table/column, inactive/deleted record, historical financial/purchase fact and stored file needs an explicit preserved destination and reconciliation. No age/name-based omission is authorized. Analytics may improve, with documented metric definitions and traceable historical facts; see [financial history](migration/financial-history.md). Partial development snapshots are not the final migration.
