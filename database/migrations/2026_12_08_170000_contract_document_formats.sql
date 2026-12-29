-- Unit-number layouts are document variants, not changes to commercial facts.
ALTER TABLE contracts.document_artifacts ADD COLUMN unit_format text NOT NULL DEFAULT 'both' CHECK(unit_format IN('both','vendor','internal'));
ALTER TABLE contracts.document_artifacts DROP CONSTRAINT document_artifacts_pkey;
ALTER TABLE contracts.document_artifacts ADD PRIMARY KEY(kind,record_id,revision,unit_format);
