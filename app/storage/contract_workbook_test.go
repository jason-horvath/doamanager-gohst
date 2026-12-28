package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestContractWorkbooks(t *testing.T) {
	if os.Getenv("DOA_CONTRACT_SORT_SOURCE") == "" {
		t.Skip("requires local contract tool setup")
	}
	t.Chdir("../..")
	r := &ContractLocalWorkbook{}
	ctx := context.Background()
	for _, csv := range []string{"Billboard ID\n20\n10\n", "Unit,Rank\nABC-1,2\nABC-2,1\n"} {
		book, e := r.Read(ctx, "order.csv", []byte(csv))
		if e != nil || len(book.Sheets) != 1 || len(book.Sheets[0].Rows) != 3 {
			t.Fatal(book, e)
		}
	}
	encoded, e := exec.Command(".local/contract-tools/bin/python", "-c", "import openpyxl,io,base64;w=openpyxl.Workbook();s=w.active;s.title='Campaign';s.append(['Billboard ID','Rank']);s.append([20,2]);s.append([10,1]);b=io.BytesIO();w.save(b);print(base64.b64encode(b.getvalue()).decode())").Output()
	if e != nil {
		t.Fatal(e)
	}
	data, e := base64.StdEncoding.DecodeString(string(encoded[:len(encoded)-1]))
	if e != nil {
		t.Fatal(e)
	}
	book, e := r.Read(ctx, "order.xlsx", data)
	if e != nil || book.Sheets[0].Name != "Campaign" || book.Sheets[0].Rows[1][0] != "20" {
		t.Fatal(book, e)
	}
	if _, e = r.Read(ctx, "macro.exe", []byte("not a workbook")); e == nil {
		t.Fatal("unsupported format accepted")
	}
}

func TestContractPDFWithoutAttachmentsIsFullyFlushed(t *testing.T) {
	if os.Getenv("DOA_CONTRACT_SORT_SOURCE") == "" {
		t.Skip("requires local offline document tools")
	}
	t.Chdir("../..")
	renderer := &ContractLocalPDF{}
	pdf, e := renderer.Render(context.Background(), []byte("<h1>Complete document</h1>"+strings.Repeat("<p>Verification paragraph for complete document transport.</p>", 1400)), nil)
	if e != nil || len(pdf) <= 65536 || !bytes.HasSuffix(bytes.TrimSpace(pdf), []byte("%%EOF")) {
		t.Fatal("truncated document", len(pdf), e)
	}
	cmd := exec.Command(".local/contract-tools/bin/python", "-c", "import io,sys;from pypdf import PdfReader;p=PdfReader(io.BytesIO(sys.stdin.buffer.read()));assert len(p.pages)>1;print(len(p.pages))")
	cmd.Stdin = bytes.NewReader(pdf)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
}
