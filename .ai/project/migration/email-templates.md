# Email presentation and authenticated links

Preserve message behavior while refreshing its presentation. New emails need clear branding, readable typography, restrained color, useful context and prominent task links, with mobile layouts and accessible contrast. Most site pages remain internal; emailed campaign links open an authenticated workspace.

## Legacy evidence

The email template system has several owners, not one universal database template:

- `PHPMailer::formatEmail()` in `class.phpmailer.php:3271` wraps greeting/header/intro/body with branding and confidentiality content. It has a disabled older branch, an active branded wrapper and an unwrapped `useTemplate != 1` mode. Preserve intentional unwrapped/custom sends.
- `class.messages.php` contains typed RFP/creative messages and `{variable}` substitutions; `class.systemTemplate.php` includes validation and RFP receipt templates with `{:variable}` substitutions.
- `proposal_queueRFP.php`, IO/contract/hold/POP/availability mail scripts and `Proposal` methods assemble their own business content, tables, overrides and recipients. RFP custom text also supports `{PORTAL_LINK}` and `{TEMPLATE_LINK}`.
- `edit_newMessage.php` supports staff customization, subject/body overrides, template selection and test sends; mass-mail expansion uses its saved content and branding choice.
- `EmailQueue` adds open tracking, unsubscribe handling and some vendor/SMS links. Rendering/dispatch differences must be reconciled with [delivery behavior](email-delivery.md).
- The generic `templates` table and `Template` class also serve other document/media workflows. Do not assume all stored HTML templates are email templates or that a source placeholder-options table is installed/used everywhere.

## Shared composition contract

Introduce typed notification kinds and versioned email views with a shared layout/components and typed placeholder data. The shared notification service resolves recipient scope and snapshots subject, HTML/text, sender/reply-to/CC, template version and attachment identities before queueing. Template rendering cannot independently query companies/campaigns or decide permissions.

Maintain a per-message inventory of trigger, recipients/defaults/overrides, subject, mandatory wording, campaign/vendor/date fields, CTA destination, attachment contents/names, branding, custom-text rules, tracking/unsubscribe behavior and business side effects. Preserve deadlines, confidentiality/contractual wording and operational distinctions. A visual refresh is not permission to change when a request is sent or what acknowledging/signing it means.

Author new views with the same brand tokens and a supported subset of Tailwind utilities; compile the email stylesheet and inline essential declarations into the final HTML. Use email-compatible markup and a useful text alternative, without JavaScript or a dependency on website CSS/Vite assets. Gmail supports a defined CSS subset and may ignore unsupported declarations; see [Google's CSS reference](https://developers.google.com/workspace/gmail/design/css). Verify actual output in representative Gmail, Outlook and mobile clients before rollout rather than assuming browser preview proves email compatibility.

Preserve editable message content using an explicit sanitized rich-text contract, escaped typed substitutions and validated links. Do not evaluate database-defined PHP/SQL/template expressions. Keep authoritative fields/required wording distinct from staff-editable text. Test/preview sends use designated recipients and the same composition path without triggering campaign status changes or marking real recipients as contacted.

Historic sent HTML, original subject/body, attachments and template provenance remain unchanged. Applying the new design to future sends must not rewrite the mail archive or enqueue old records.

## Straightforward resource links

Canonical authenticated links use numeric company/campaign/resource IDs, for example `/portal/companies/42/campaigns/123/rfp`. `Proposal::getVendorLink()` currently translates IDs into company/proposal/contact private keys and the portal resolves them back. The new path uses authorized repositories directly; do not introduce another general public-key/proxy lookup layer for ordinary navigation.

IDs identify resources; session identity plus service policies authorize them. Signed-out users go to the dedicated login page and resume a validated local destination afterward. Signed-in users must have the requested company membership and campaign/document permission on each read/write/download; changing the numeric ID cannot grant access. A link does not choose a contact identity or alter membership.

Old `c/ct/p` keys remain protected migration aliases so already-issued links can resolve to the correct authenticated destination. They never create a session, set/reset a password or bypass company policy. Preserve their source mappings as historical data without using them in newly generated ordinary links.

Invitation/recovery tokens serve those narrow single-use expiring purposes only. Any intentional anonymous document share needs explicit product authorization and a separately scoped/revocable grant; it is not a general portal login link. Tracking/unsubscribe identifiers authorize only their defined event/preference behavior and never expose business records.

## Acceptance

Compare each message's normalized business content, recipient set, dates, attachment names/checksums, overrides, sender/CC, CTA targets and side effects using sanitized fixtures. Add visual review of long names/tables, narrow screens, dark mode/images disabled, text alternatives and actionable links. Verify old and new links for signed-out, authorized, wrong-company and revoked users; scanners following GET links must not sign, accept invitations, reset passwords or submit responses.
