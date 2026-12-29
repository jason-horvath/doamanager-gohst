-- Match the page's explicit placement of unknown source dates; otherwise the
-- descending default requires sorting the entire master catalog before LIMIT.
DROP INDEX documents.document_library_date;
CREATE INDEX document_library_date ON documents.records((data->>'datetime') DESC NULLS LAST,id DESC);
CREATE INDEX document_library_date_oldest ON documents.records((data->>'datetime') ASC NULLS LAST,id ASC);
