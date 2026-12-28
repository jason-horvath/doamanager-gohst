package storage

import (
	"context"
	"os"
	"os/exec"
	"testing"
)

func TestLocationCSVQuotesAndMultiline(t *testing.T) {
	book, e := (&LocationsWorkbook{}).Read(context.Background(), "points.csv", []byte("\xef\xbb\xbfName,Number,Address,ZIP\r\n\"Store, west\",00021,\"12 Main\nSuite 2\",00123\r\n"))
	if e != nil {
		t.Fatal(e)
	}
	r := book.Sheets[0].Rows
	if len(r) != 1 || r[0][0] != "Store, west" || r[0][1] != "00021" || r[0][2] != "12 Main\nSuite 2" || r[0][3] != "00123" {
		t.Fatal("Quoted CSV data changed", r)
	}
}
func TestLocationXLSXTextAndZeroMasks(t *testing.T) {
	if os.Getenv("DOA_LOCATIONS_WORKBOOK_TEST") != "1" {
		t.Skip("Local offline workbook tools required")
	}
	t.Chdir("../..")
	raw, e := exec.Command(".local/contract-tools/bin/python", "-c", `import openpyxl,io,sys;w=openpyxl.Workbook();s=w.active;s.append(['Name','Number','ZIP','Latitude','Longitude']);s.append(['Store',21,123,0.2,0]);s['B2'].number_format='00000';s['C2'].number_format='00000';b=io.BytesIO();w.save(b);sys.stdout.buffer.write(b.getvalue())`).Output()
	if e != nil {
		t.Fatal(e)
	}
	book, e := (&LocationsWorkbook{}).Read(context.Background(), "stores.xlsx", raw)
	if e != nil {
		t.Fatal(e)
	}
	row := book.Sheets[0].Rows[0]
	if row[1] != "00021" || row[2] != "00123" || row[3] != "0.2" || row[4] != "0" {
		t.Fatal("Excel zero masks or coordinate precision changed", row)
	}
}
