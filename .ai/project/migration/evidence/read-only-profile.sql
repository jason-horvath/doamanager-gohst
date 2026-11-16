-- MySQL source profiling only. Select doa_manager or doa_idon_manager in the
-- client's connection configuration. No credentials belong in this file.
-- Run each installation separately. Results are aggregates, not source exports.
SET SESSION TRANSACTION READ ONLY;
SET SESSION MAX_EXECUTION_TIME = 15000;
START TRANSACTION READ ONLY;

SELECT 'proposals' AS entity, COUNT(*) AS records FROM proposal
UNION ALL SELECT 'billboards', COUNT(*) FROM billboard
UNION ALL SELECT 'companies', COUNT(*) FROM company
UNION ALL SELECT 'contacts', COUNT(*) FROM contacts
UNION ALL SELECT 'flights', COUNT(*) FROM flight_date
UNION ALL SELECT 'layouts', COUNT(*) FROM proposal_spreadsheet
UNION ALL SELECT 'layout_fields', COUNT(*) FROM lu_spreadsheet_order
UNION ALL SELECT 'custom_headings', COUNT(*) FROM proposalCustomFields;

SELECT COUNT(*) AS total,
       SUM(p.id IS NULL) AS missing_proposal,
       SUM(b.id IS NULL) AS missing_billboard
FROM proposal_billboard pb
LEFT JOIN proposal p ON p.id = pb.proposalId
LEFT JOIN billboard b ON b.id = pb.billboardId;

SELECT SUM(p.id IS NULL) AS missing_proposal,
       SUM(b.id IS NULL) AS missing_billboard
FROM proposal_billboard pb
LEFT JOIN proposal p ON p.id = pb.proposalId
LEFT JOIN billboard b ON b.id = pb.billboardId
WHERE pb.rowStatus = 1;

SELECT COUNT(*) AS duplicate_groups, COALESCE(SUM(n - 1), 0) AS excess_rows
FROM (
    SELECT COUNT(*) AS n FROM proposal_billboard
    WHERE rowStatus = 1 GROUP BY proposalId, billboardId HAVING COUNT(*) > 1
) x;

SELECT COUNT(*) AS total,
       SUM(CAST(startDate AS CHAR) = '0000-00-00') AS zero_start,
       SUM(CAST(endDate AS CHAR) = '0000-00-00') AS zero_end,
       SUM(endDate < startDate) AS reversed
FROM proposal;

SELECT COUNT(*) AS total, SUM(endDate < startDate) AS reversed FROM flight_date;

SELECT COUNT(*) AS total,
       SUM(latitude IS NULL OR longitude IS NULL) AS incomplete,
       SUM(latitude = 0 AND longitude = 0) AS zero_pair,
       SUM(latitude NOT BETWEEN -90 AND 90 OR longitude NOT BETWEEN -180 AND 180) AS invalid
FROM billboard;

SELECT COUNT(*) AS duplicate_groups, COALESCE(SUM(n - 1), 0) AS excess_rows
FROM (
    SELECT COUNT(*) AS n FROM proposal_spreadsheet
    WHERE rowStatus = 1 AND proposalId > 0 GROUP BY proposalId HAVING COUNT(*) > 1
) x;

SELECT COUNT(*) AS fields,
       SUM(excelFormula IS NOT NULL AND excelFormula <> '') AS calculation_flags,
       SUM(autosuggest IS NOT NULL AND autosuggest <> '') AS autosuggest_fields
FROM lu_spreadsheet_order;

SELECT COUNT(*) AS total,
       SUM(TRIM(COALESCE(email, '')) = '') AS blank_email,
       SUM(password IS NULL OR password = '') AS no_password,
       SUM(password REGEXP '^[0-9a-fA-F]{32}$') AS md5_shaped,
       SUM(needsSetup = 1) AS needs_setup,
       SUM(rowStatus = 1 AND status = 1) AS active_contacts,
       SUM(email <> TRIM(email)) AS surrounding_whitespace
FROM contacts;

SELECT COUNT(*) AS duplicate_email_groups,
       COALESCE(SUM(n), 0) AS rows_in_groups,
       COALESCE(SUM(n - 1), 0) AS excess_rows,
       SUM(companies > 1) AS multi_company_groups,
       SUM(passwords > 1) AS conflicting_nonempty_hash_groups
FROM (
    SELECT COUNT(*) AS n, COUNT(DISTINCT companyId) AS companies,
           COUNT(DISTINCT NULLIF(password, '')) AS passwords
    FROM contacts WHERE TRIM(COALESCE(email, '')) <> ''
    GROUP BY LOWER(TRIM(email)) HAVING COUNT(*) > 1
) x;

SELECT COUNT(*) AS duplicate_email_groups,
       COALESCE(SUM(n), 0) AS rows_in_groups,
       SUM(companies > 1) AS multi_company_groups,
       SUM(passwords > 1) AS conflicting_nonempty_hash_groups
FROM (
    SELECT COUNT(*) AS n, COUNT(DISTINCT ct.companyId) AS companies,
           COUNT(DISTINCT NULLIF(ct.password, '')) AS passwords
    FROM contacts ct JOIN company c ON c.id = ct.companyId
    WHERE ct.status = 1 AND ct.rowStatus = 1 AND c.status = 1
      AND TRIM(COALESCE(ct.email, '')) <> ''
    GROUP BY LOWER(TRIM(ct.email)) HAVING COUNT(*) > 1
) x;

SELECT COUNT(*) AS total, SUM(c.id IS NULL) AS missing_company
FROM contacts ct LEFT JOIN company c ON c.id = ct.companyId;

SELECT 'availability' AS responsibility, availabilityContact AS legacy_value, COUNT(*) AS records
FROM contacts GROUP BY availabilityContact
UNION ALL SELECT 'production', prodContact, COUNT(*) FROM contacts GROUP BY prodContact
UNION ALL SELECT 'contracts', contractContact, COUNT(*) FROM contacts GROUP BY contractContact
UNION ALL SELECT 'billing', billingContact, COUNT(*) FROM contacts GROUP BY billingContact
UNION ALL SELECT 'location', locationContact, COUNT(*) FROM contacts GROUP BY locationContact
UNION ALL SELECT 'pop', popContact, COUNT(*) FROM contacts GROUP BY popContact
UNION ALL SELECT 'programmatic', programmaticContact, COUNT(*) FROM contacts GROUP BY programmaticContact;

SELECT gType, COUNT(*) AS records,
       SUM(document IS NULL OR TRIM(document) = '') AS empty_path,
       SUM(document REGEXP '^https?://') AS http_path,
       SUM(document LIKE 'gs://%') AS gs_path
FROM document GROUP BY gType;

SELECT LOWER(type) AS file_type, COUNT(*) AS records
FROM document GROUP BY LOWER(type) ORDER BY records DESC LIMIT 16;

SELECT COUNT(*) AS total, SUM(d.id IS NULL) AS missing_document
FROM documentlookup dl LEFT JOIN document d ON d.id = dl.documentId;

SELECT COUNT(*) AS records FROM email_queue;

SELECT rowStatus, failedAttempts, permanentFail,
       CASE WHEN datetimeSent = '0000-00-00 00:00:00' THEN 'unsent'
            WHEN datetimeSent IS NULL THEN 'null_sent_time'
            ELSE 'sent_timestamp' END AS delivery_state,
       COUNT(*) AS records
FROM email_queue
GROUP BY rowStatus, failedAttempts, permanentFail, delivery_state
ORDER BY delivery_state, failedAttempts, rowStatus, permanentFail;

SELECT COUNT(*) AS due_under_5, MIN(datetimeDesired) AS oldest_due
FROM email_queue
WHERE rowStatus = 1 AND failedAttempts < 5
  AND datetimeSent = '0000-00-00 00:00:00' AND datetimeDesired <= NOW();

EXPLAIN SELECT id FROM email_queue
WHERE rowStatus = 1 AND failedAttempts < 5
  AND datetimeSent = '0000-00-00 00:00:00' AND datetimeDesired <= NOW()
ORDER BY datetimeDesired, id LIMIT 100;

ROLLBACK;
