package migration

import (
	"strings"
	"testing"
	"time"
)

func TestExportRequiresSupportedTablesAndSafeIdentifiers(t *testing.T) {
	columns := map[string][]Column{}
	for _, table := range Tables {
		columns[table] = []Column{{Name: SourceKey(table), Type: "int"}}
	}
	query, err := ExportSQL(columns, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(query, "START TRANSACTION WITH CONSISTENT SNAPSHOT") != 1 || !strings.Contains(query, "TRANSACTION READ ONLY") || strings.Count(query, "'table_end'") != len(Tables) || !strings.HasSuffix(query, "ROLLBACK;\n") {
		t.Fatal("export is not one bounded read-only snapshot")
	}
	columns["company"] = []Column{{Name: "id` FROM company; DROP TABLE company;--"}}
	if _, err := ExportSQL(columns, time.Now()); err == nil {
		t.Fatal("unsafe metadata identifier accepted")
	}
	delete(columns, "company")
	if _, err := ExportSQL(columns, time.Now()); err == nil {
		t.Fatal("incomplete schema accepted")
	}
}

func TestOriginalSixTableProfileRemainsSupported(t *testing.T) {
	columns := map[string][]Column{}
	for _, table := range CoreTables {
		columns[table] = []Column{{Name: SourceKey(table), Type: "int"}}
	}
	version, tables, err := profile(columns)
	if err != nil || version != 1 || len(tables) != 6 {
		t.Fatalf("original snapshot profile lost: %d %v", version, err)
	}
	if _, err = ExportSQL(columns, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestVersionTwoProfileRemainsSupported(t *testing.T) {
	columns := map[string][]Column{}
	for _, table := range CampaignTables {
		columns[table] = []Column{{Name: SourceKey(table), Type: "int"}}
	}
	version, tables, err := profile(columns)
	if err != nil || version != 2 || len(tables) != 15 {
		t.Fatal("version two compatibility lost", err)
	}
	if _, err = ExportSQL(columns, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestActivityProfileAndCompositeRelationshipExport(t *testing.T) {
	old := map[string][]Column{}
	for _, table := range ActivityTables {
		old[table] = []Column{{Name: SourceKey(table), Type: "int"}}
	}
	version, _, err := profile(old)
	if err != nil || version != 4 {
		t.Fatal("version four compatibility lost", err)
	}
	all := map[string][]Column{}
	for _, table := range Tables {
		all[table] = []Column{{Name: SourceKey(table), Type: "int"}}
	}
	all["proposal_contact"] = []Column{{Name: "proposalId", Type: "int"}, {Name: "contactId", Type: "int"}, {Name: "avail", Type: "int"}}
	sql, err := ExportSQL(all, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, "'source_id',ROW_NUMBER() OVER (ORDER BY `proposalId`,`contactId`,`avail`)") {
		t.Fatal("composite source rows need distinct envelope identities without invented data columns")
	}
}
