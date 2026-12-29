-- Authentication remains distinct from CRM contacts and delivery responsibilities.
ALTER TABLE users ADD COLUMN auth_version bigint NOT NULL DEFAULT 1 CHECK(auth_version>0);
ALTER TABLE users ADD COLUMN profile_revision bigint NOT NULL DEFAULT 1 CHECK(profile_revision>0);
ALTER TABLE users ADD COLUMN email_verified_at timestamptz;
INSERT INTO roles(name,description) VALUES('vendor','External vendor account; company access requires explicit membership') ON CONFLICT(name) DO NOTHING;
CREATE SCHEMA portal;
ALTER TABLE crm.contacts ADD CONSTRAINT crm_contact_company_identity UNIQUE(id,company_id);
CREATE TABLE portal.memberships(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 company_id bigint NOT NULL REFERENCES crm.companies(id),account_id bigint REFERENCES users(id),
 login_email text NOT NULL CHECK(login_email=lower(btrim(login_email)) AND login_email<>''),
 state text NOT NULL CHECK(state IN('invited','active','revoked')),revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
 created_by bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp(),accepted_at timestamptz,revoked_at timestamptz,
 UNIQUE(company_id,login_email),UNIQUE(id,company_id),CHECK(state<>'active' OR account_id IS NOT NULL)
);
CREATE UNIQUE INDEX portal_account_company ON portal.memberships(account_id,company_id) WHERE account_id IS NOT NULL;
CREATE INDEX portal_membership_account ON portal.memberships(account_id,state,company_id);
CREATE TABLE portal.membership_contacts(
 membership_id bigint NOT NULL,company_id bigint NOT NULL,contact_id bigint NOT NULL,
 PRIMARY KEY(membership_id,contact_id),
 FOREIGN KEY(membership_id,company_id) REFERENCES portal.memberships(id,company_id),
 FOREIGN KEY(contact_id,company_id) REFERENCES crm.contacts(id,company_id)
);
CREATE INDEX portal_contact_membership ON portal.membership_contacts(contact_id,membership_id);
CREATE TABLE portal.invitations(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,membership_id bigint NOT NULL REFERENCES portal.memberships(id),
 contact_id bigint NOT NULL REFERENCES crm.contacts(id),membership_revision bigint NOT NULL,
 token_hash bytea NOT NULL UNIQUE CHECK(octet_length(token_hash)=32),expires_at timestamptz NOT NULL,
 created_by bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp(),accepted_at timestamptz,revoked_at timestamptz,
 CHECK(expires_at>created_at),CHECK(accepted_at IS NULL OR revoked_at IS NULL)
);
CREATE UNIQUE INDEX portal_one_pending_invite ON portal.invitations(membership_id) WHERE accepted_at IS NULL AND revoked_at IS NULL;
CREATE TABLE portal.audit_events(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,membership_id bigint REFERENCES portal.memberships(id),
 account_id bigint REFERENCES users(id),actor_id bigint NOT NULL REFERENCES users(id),
 action text NOT NULL,occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX portal_audit_membership ON portal.audit_events(membership_id,id DESC);
INSERT INTO activity.event_types(code,label,category) VALUES
 ('vendor_access_invited','Vendor access invited','sales'),('vendor_access_accepted','Vendor access accepted','vendor'),('vendor_access_revoked','Vendor access revoked','sales');
