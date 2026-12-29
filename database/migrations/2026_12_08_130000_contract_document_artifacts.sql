-- Every rendered version retains its actual bytes independently of future
-- renderer changes, signatures, cancellations, party edits and asset replacements.
CREATE TABLE contracts.document_artifacts(
 kind text NOT NULL,record_id bigint NOT NULL,revision bigint NOT NULL CHECK(revision>0),
 asset_id bigint NOT NULL REFERENCES contracts.assets(id),document_hash text NOT NULL,
 reconstructed boolean NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(kind,record_id,revision),FOREIGN KEY(kind,record_id) REFERENCES contracts.records(kind,id)
);
