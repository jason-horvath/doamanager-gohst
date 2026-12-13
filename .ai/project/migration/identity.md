# External accounts, company membership, and contact responsibilities

Current scope: DOA only; IDON findings remain historical audit evidence. See [scope.md](../scope.md).

Priority: foundational replacement work. This is a private staff platform; vendors are the only external interactive users. External human access is the narrower vendor portal. Machine-to-machine APIs use separately scoped service credentials. Agency/advertiser/client contacts remain business and recipient records, not additional portal user types. Keep internal-only data and permissions explicit. The CRM contact directory must no longer double as the credential store.

## Measured identity data

Read-only local aggregate checks, November 16, 2026. No emails, password hashes, private keys or individual identities are stored in the evidence.

| Metric | DOA | IDON |
| --- | ---: | ---: |
| Contact rows | 5,368 | 691 |
| Blank/whitespace-only email | 317 | 170 |
| No stored password | 4,241 | 689 |
| MD5-shaped password values | 1,127 | 2 |
| Repeated normalized nonblank emails | 509 groups / 1,233 rows | 55 groups / 120 rows |
| Repeated-email groups spanning multiple companies | 411 | 33 |
| Repeated-email groups with differing nonempty hashes | 1 | 0 |
| Repeated email/company combinations | 126 groups / 134 excess rows | 25 groups / 25 excess rows |
| Active-company/active-contact repeated-email groups | 284 groups / 699 rows | 29 groups / 64 rows |
| Active repeated-email groups spanning companies | 259 | 25 |
| Contacts referencing missing companies | 15 | 11 |

Here normalized means `LOWER(TRIM(email))`; this is a profiling definition, not validation that the address is valid or owned. The active-login query follows current predicates (`ct.status=1`, `ct.rowStatus=1`, `company.status=1`) and does not add a company row-status predicate the current login lacks. MD5-shaped values were counted by format without extracting hashes.

Repeated contact emails are legitimate CRM data in many cases. The defect is ambiguous identity/authorization, not simply absence of a unique constraint on `contacts.email`. A UNIQUE index there would reject necessary multi-company relationships and still mix two different concepts.

## Current flow and defects

| Flow | Inspected behavior | Problem to correct |
| --- | --- | --- |
| Login (`vendor-actions/login.php:46`) | Normalize input partly, hash with MD5, select matching active contact rows, then use `$row[0]` without ordering | Company depends on an unspecified first row; ambiguous rows may have different credentials; no independent account identity |
| Multi-company list (`login.php:61`) | Only contact rows matching the submitted password enter `multiCompany`; existing session list is not rebuilt from a canonical account membership set | Missing companies when hashes diverge; stale company choices can survive subsequent logins |
| Company switching (`index.php:13`) | Compare current/target contact email, then mutate session contact/company keys | Email equality is the membership check; no canonical account/membership verification. It calls `Company::loadByPrivateKey()` using a numeric company ID, which needs correction rather than preservation |
| Password reset request (`login.php:7`) | Query every matching email, choose first row, email a link containing long-lived company/contact private keys | First-row selection again; no dedicated single-use/expiring recovery credential |
| Password reset landing (`index.php:28`) | A GET with those keys clears passwords for every contact with that email | Visiting/replaying a link changes credentials before a new password is submitted; scope is all same-email contacts |
| First-time setup (`index.php:91`, `createAccount.php`) | POST `pw1` writes password before the later page gating; confirmation is client-side in the setup page | Needs a verified invite/recovery purpose and server-side confirmation/strength checks, not possession of reusable CRM keys |
| Setup company choices (`index.php:95`) | Query `WHERE ct.id=<one id>` and populate the list only if more than one result | Cannot discover the actual multiple-company memberships from a single-ID query |
| Set password (`Contact::setPassword`, `class.contact.php:98`) | Update every row where lowercased email matches, using MD5 | A per-contact operation changes other company rows; normalization differs from login's trim; credentials are coupled globally by text |
| Existing-contact matching (`Contact::contactExists`, `class.contact.php:107`) | Return the first active matching email across companies | Can reuse the wrong company contact unless callers explicitly compensate |
| Portal contact administration (`edit_contact.php`) | New contacts require an administrator-entered password; same-company contacts can be edited/deactivated; setters still target all same-email rows | Company permission must not imply control over the person's account credentials at other companies; invite users instead of choosing their password |
| Staff password clear (`summaryCompany_contacts.php:4`) | Clear a contact's password and tell staff the person can create one next login | Clearing a hash is not a reliable recovery workflow; use a scoped recovery invitation and audited administrative action |
| Setup gates (`index.php:113–149`) | Blank password/needsSetup and session keys choose pages; campaign object is unset in several branches | Account verification, profile completeness, company completeness and authorization are conflated; campaign deep-link intent can be lost |
| Session lifecycle | Inspected portal login/setup/switch paths do not rotate the session ID; company selection is mutable global session state | Add identity/session rotation and prevent cross-tab actions from using a company changed in another tab |

These are source-confirmed weaknesses. The unordered first-row choice explains ambiguity without needing a race. A specific production concurrency incident was not reproduced; concurrent invitation/setup, overlapping requests, and cross-tab company switching must receive dedicated tests in the replacement.

The inspected portal contact editor also exposes `internalNote` and treats company association as broad editing access. Define staff-only fields and membership-management permissions explicitly. Do not preserve accidental exposure just to claim UI parity.

## Proposed account model

```text
account ── account_email / credential / sessions / recovery tokens
   │
   └── company_membership ── company
           │                  │
           ├── access roles   └── company_contact ── contact details
           └── contact links             │
                                         ├── contact_responsibility
                                         └── recipient defaults/overrides
```

- **Account:** stable authenticating principal. One unique verified normalized login email per installation initially, enforced in PostgreSQL; original display email retained. Staff grants are provisioned separately and never inherited from an external contact email match. No anonymous public registration into an internal staff role.
- **Company contact:** business relationship with names/title/phones/addresses, delivery email, status and history. May exist without portal access, including billing-only recipients and historical contacts. Several contacts may legitimately share a delivery address.
- **Company membership:** explicit vendor account → authorized vendor company access, state (`invited`, `active`, `suspended`, `revoked`), roles, inviter/acceptance timestamps and version. Unique active logical membership per account/company; resource/team/plant restrictions remain expressible. A company being an agency/client or sharing a contact email does not make it eligible for portal access.
- **Membership-contact link:** preserves which company contact(s) the account represents; don't merge their history just because email matches. Historical campaign/recipient records continue to resolve to their original source contact.
- **Credential/recovery/invitation:** separate account-level records. Password changes target account ID, never all contacts with matching text. Invite scope includes installation, intended company/membership, role grant and intended verified address.

Normalization policy: trim outer whitespace and apply the agreed case-insensitive login policy consistently in Go and the database; validate addresses and preserve the original form. Do not strip dots/plus tags or merge different domains by provider heuristics. Empty CRM emails do not create accounts. Decide shared-mailbox handling explicitly: a shared operational address can remain a recipient without a login; individual accountable logins are preferable. Do not infer that every contact using a shared inbox is the same person.

DOA and IDON keep separate identities initially. Equal email across the installations does not grant cross-site access. If future single sign-on is desired, treat account linking as an explicit verified migration rather than a string join.

## Reliable first-time onboarding

1. Authorized staff or a delegated vendor-company membership manager adds a contact and chooses whether to invite vendor portal access. Validate that the company is eligible for vendor access. A contact without access remains valid CRM data. Vendor managers can grant only vendor roles within their own delegated scope, never staff access.
2. Create/reuse an explicit pending membership/invitation, with a random token stored only as a hash, expiry, purpose, intended address, company and grant scope. Queue email through the transactional outbox. Re-inviting invalidates or supersedes earlier tokens under a documented policy.
3. The invitation link displays a setup/acceptance screen. GET does not change passwords, activate membership or consume the token; mail scanners cannot accept invitations accidentally.
4. On POST, validate token/purpose/expiry, CSRF, intended email, server-side password/confirmation where creating an account, and current membership/company eligibility. If the address already belongs to an account, require that account's authentication/verification; never overwrite its password because another company invited it.
5. In one transaction, lock/consume the valid invitation exactly once, create/find the unique account safely, attach/activate only the intended membership and record audit/outbox effects. Concurrent acceptance must converge on one account and one membership; a uniqueness conflict is handled deliberately, not as a blind overwrite.
6. Rotate the authenticated session, select the verified membership, and resume the authorized campaign/task deep link. Profile/company setup is a separate checklist with saved progress; missing profile fields cannot destroy account access.

User self-service: edit own permitted profile details, change password, verify a new email before switching login, manage sessions, see company memberships and notification settings, and request access/support. Changing a delivery contact address does not silently change login identity. Company managers invite/revoke memberships and manage recipients/roles; they cannot set another person's global account password. Prevent deleting the last company manager without an explicit handoff/support path.

Recovery uses a separate expiring single-use token, consistent responses, throttling, password change on validated POST, account session invalidation/rotation and notifications. Password storage/verification must use an appropriate modern password hash rather than MD5. The implementation should follow [OWASP recovery guidance](https://cheatsheetseries.owasp.org/cheatsheets/Forgot_Password_Cheat_Sheet.html), [authentication guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html), and [password storage guidance](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html). Hashing strategy/cost needs a bounded-load benchmark and a reusable GOHST implementation decision.

Migration default: invite/verify external accounts and replace MD5 credentials. A temporary legacy verification bridge is possible only with a defined sunset and unambiguous reviewed mapping; never select an arbitrary conflicting hash or grant all same-email company rows automatically. Neither approach requires retaining PHP as the runtime identity authority.

## Deterministic company context

Login authenticates one account, then queries its current permitted memberships. One membership may open directly; several show a clear company chooser. A valid deep link can choose its company after authorization. The last-used company is a preference, not a credential or authority.

Use explicit company scope in portal work routes, for example `/portal/companies/{companyID}/campaigns/{campaignID}/rfp`. Every service validates account membership and the resource-company relationship. Self-service account routes remain outside a company scope. Older shorter portal routes can resolve/redirect only after authorized resource lookup.

Do not use mutable `session.currentCompany` as the sole target of a write. Include and verify the company/membership context on each request; this lets two browser tabs work in different companies without cross-contamination. Revocation must take effect in service authorization even when an old page/session still exists. Rotation on relevant privilege changes must not make an already-rendered form silently target another company.

## Ordinary links use resource IDs

Use direct company/campaign/document IDs in authenticated URLs. `c/ct/p` private keys are retained only to resolve historical links, followed by normal login and resource authorization. They never select a person, create a session or confer access. After login resume a validated local route and verify the account's company/resource scope. See [email templates and links](email-templates.md).

## Preserve contact business responsibilities

The current fields have inconsistent encodings: availability uses `1`, production/contracts/billing/programmatic commonly use `2`, and `locationContact=2` is labeled **POP Contact** in the portal. DOA also contains rare `1` values in the other flags and a separate `popContact` field populated on only one row. IDON has these columns but essentially no populated responsibilities. The `Contact` constructor's persisted field list omits `popContact`.

There is a second layer in `company_default_contact` (avail/prod/pop/contract by company/team) and a third campaign-specific layer in `proposal_contact`. `Proposal::setDefaultContacts()` applies defaults, while other queries interpret flags directly; an `isDefaultContact` CASE checks `=1` for fields the editor commonly writes as `2`. Trace recipient selection for RFP, holds, production, IO/contracts, billing, POP and programmatic messages independently. Do not normalize with `flag > 0` and assume all selectors were equivalent.

Proposed schema: a stable responsibility catalog and `company_contact_responsibility` rows, plus scoped recipient defaults and campaign-recipient overrides. Preserve optional free-text responsibilities separately. Each assignment may carry effective status and notification preference. Explicit keys represent availability, production, contracts, billing, POP, location/inventory and programmatic; determine whether location/inventory and POP were actually distinct before migration.

**Responsibility is not an access role.** Receiving billing email does not grant invoice administration, receiving an IO does not automatically confer signing authority, and receiving a POP request does not make the contact a company manager. Support contacts with no account, recipients with several responsibilities, and several recipients for a single responsibility. Preserve opt-in/opt-out and distinguish marketing consent from required operational messages after business review.

Keep existing team/plant/default fallback and campaign overrides until their precedence is characterized. Send each intended notification once per normalized delivery address/channel while preserving all source recipient/contact attribution and correct company/campaign document access. A fallback must not select a contact from another company accidentally.

## Migration and acceptance

Create a private identity-resolution report grouping candidate rows by normalized email and company, including inactive status, missing company, conflicting hashes, names/shared inbox indicators and historical references. The repository stores counts only. Review automatic-link rules; verify account ownership/membership grants before activating access. Preserve raw source contact IDs in the import mapping and recipient audit.

Required tests before external launch:

- First invitation to a new address, invitation to an existing account, expired/revoked/reissued token, mail scanner GET, concurrent/double acceptance, and password confirmation failure.
- One address in two companies, repeated contact rows within one company, conflicting old passwords, shared inboxes, whitespace/case variants, inactive/deleted contacts/companies, missing email/company and revoked memberships.
- Concurrent login/setup/reset, company switching in two tabs, stale forms, stale permissions, revoked company access and attempted cross-company resource requests.
- Self profile/password/email/session management; verification of new address; company-manager invite/revoke limits; last-manager handoff; audited support access.
- RFP/hold/contract/IO/billing/production/POP/programmatic recipient lists against known campaign examples, including team/plant defaults, campaign overrides and deduplicated delivery.
- Staff-only note isolation, signing authority independent from recipient role, account-vs-contact deletion, and historical signed/notification attribution after merges/revocation.

Do not declare onboarding fixed merely because an email can log in. Reliable identity, correct company selection, self-service recovery and business recipient routing must all pass together.

Implementation checkpoint (2026-11-17): [vendor-access.md](vendor-access.md) records the explicit membership/invitation/self-service foundation and real-data concurrency/ownership checks. Initial delivery is a staff-copyable link, not automated mail; recovery, verified email change, manager delegation and all workflow recipients remain open acceptance items.
