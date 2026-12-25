# Requested proposal formats

This increment completes the requested media-format preference editor from `edit_proposal.php` and `Proposal::saveAdvertisingTypes`. It is the first bounded commercial-editing increment, separate from stage changes, commercial prices/dates and campaign duplication.

The original deletes every association and reinserts submitted IDs, and may reset default contacts when preferences change. The replacement keeps the imported source immutable, stores a revisioned native selection, and records the actor, reason and exact before/after values. An empty selection deliberately means any format. Inactive or unresolved source associations remain visible and removable; only active catalog entries may be newly selected. Removing a preference never removes selected boards, quotes, drafts, issued documents or custom contacts, and never sends email.

A shared service supplies HTML and API reads, preview and save. Every save requires a preview token covering the source/catalog proof, normalized proposed selection and current eligibility impact. Source/catalog edits, concurrent saves and changing eligibility require a fresh preview. No-op saves do not manufacture revisions. Source snapshot completeness is required for editing.

RFP eligibility, vendor response validation, RFP display and response coverage consume one effective rule view; the original typed projections remain unchanged. Preview counts are computed through the same SQL eligibility function used by RFPs, with an explicit candidate-format argument. Counts distinguish eligible inventory/vendors, affected existing requests, selected boards outside preferences and saved draft answers that need review. Counts are live observations, not guaranteed inventory holds. Existing recipients and immutable delivery/issue evidence are preserved.

The editor has searchable, keyboard-operable format choices, an explicit any-format state, review/save controls, bounded recent history and links to RFP, coverage and Media. Only its TypeScript entry loads on this screen. Follow-up commercial/stage/version/duplicate work remains in the queue.

Preference revisions are distinct from the original proposal version number. Business proposal version/stage/duplicate commands remain pending; this increment does not claim to implement the complete legacy commercial form. Published request envelopes and issued files remain frozen, with explicit follow-up required when current preferences change. Impact counts include current native published requests gaining or losing eligible boards.
