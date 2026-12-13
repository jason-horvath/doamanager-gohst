package activity

import (
	"encoding/json"
	"gohst/app/models"
	"strings"
	"testing"
)

func TestLegacyAssetAliasesAndUnsafeReferences(t *testing.T) {
	for _, source := range []string{"documents/2026/a.jpg", "/documents/2026/a.jpg", "../DOA/documents/2026/a.jpg", "DOA/documents/2026/a.jpg", "https://doamanager.com/documents/2026/a.jpg"} {
		if AssetKey(source) != "documents/2026/a.jpg" {
			t.Fatalf("known alias lost: %s", source)
		}
	}
	for _, source := range []string{"../../private.jpg", "documents/../private.jpg", "documents/%2e%2e/private.jpg", "documents/a.svg", "documents/a.php", "documents/.secret.jpg", "https://outside.invalid/documents/a.jpg", "//outside.invalid/documents/a.jpg", "javascript:alert(1)", "documents/a.jpg?token=secret", "documents\\a.jpg"} {
		if AssetKey(source) != "" {
			t.Fatalf("unsafe reference accepted: %s", source)
		}
	}
}
func TestPresentationDoesNotExposePrivateSourcePayloads(t *testing.T) {
	e := models.ActivityEvent{ID: 12, Title: "Example", SourceMetadata: json.RawMessage(`{"fileName":"original.jpg","privateKey":"never-public","note":"Retain notes","mediaUrls":["https://outside.invalid/documents/a.jpg"]}`), Enrichment: json.RawMessage(`{"document":{"path":"documents/private-name.jpg","name":"original.jpg"}}`), ThumbnailSource: "documents/local.jpg"}
	Present(&e, map[string]bool{"documents/local.jpg": true})
	raw, _ := json.Marshal(e)
	if strings.Contains(string(raw), "never-public") || strings.Contains(string(raw), "private-name") || strings.Contains(string(raw), "outside.invalid") {
		t.Fatal("private source data exposed")
	}
	if len(e.Images) != 1 || e.Images[0].URL != "/activity/media/12/0" {
		t.Fatal("authenticated preview route missing")
	}
}

func TestCardHeadingsChangesFileSizesAndMapCoordinates(t *testing.T) {
	e := models.ActivityEvent{EventType: "proposal_document_attached", Title: "Internal document attached to proposal", SourceMetadata: json.RawMessage(`{"fileName":"Campaign contract.pdf","fileSize":44032,"changes":[{"label":"Product","old":"Before","new":"After"}]}`), Enrichment: json.RawMessage(`{"document":{"name":"Campaign contract.pdf","size":"44032"},"board":{"latitude":"40.7128","longitude":"-74.0060","unit":"NY-12"}}`)}
	Present(&e, nil)
	if e.PrimaryText != "Campaign contract.pdf" || len(e.Indicators) != 1 || e.Indicators[0].Value != "Before → After" || len(e.MapPoints) != 1 {
		t.Fatal("card context presentation changed")
	}
	if fileSize("44032") != "43.0 KB" {
		t.Fatal("file sizes not human readable")
	}
	for _, coords := range []string{`{"latitude":"0","longitude":"0"}`, `{"latitude":"NaN","longitude":"1"}`, `{"latitude":"91","longitude":"1"}`, `{"latitude":"1","longitude":"181"}`} {
		e.Enrichment = json.RawMessage(`{"board":` + coords + `}`)
		Present(&e, nil)
		if len(e.MapPoints) != 0 {
			t.Fatal("invalid coordinates became map markers")
		}
	}
}

func TestAvailablePDFPreviewAndBusinessOpenRoute(t *testing.T) {
	id := int64(42)
	e := models.ActivityEvent{ID: 12, SubjectType: "billboard", SubjectID: &id, SourceMetadata: json.RawMessage(`{}`), Enrichment: json.RawMessage(`{"document":{"path":"documents/contract.pdf","name":"contract.pdf"}}`)}
	Present(&e, map[string]bool{"documents/contract.pdf": true})
	if e.PDFPreviewURL != "/activity/12/document?preview=1" || e.OpenURL != "/inventory/42" {
		t.Fatal("document preview or record route missing")
	}
	if sourceDateTime("2026-09-08 14:35:00.000000") != "9/8/2026 2:35 PM" {
		t.Fatal("source time formatting changed")
	}
}

func TestRFPActivityOpensAuthorizedStaffReview(t *testing.T) {
	id := int64(42)
	e := models.ActivityEvent{EventType: "vendor_response_declined", SubjectType: "proposal", SubjectID: &id, CampaignID: &id, SourceMetadata: json.RawMessage(`{"rfpCompanyId":12,"vendorName":"Example vendor","note":"No inventory"}`)}
	Present(&e, nil)
	if e.OpenURL != "/campaigns/42/rfp/vendors/12/response" || e.PrimaryText != "Example vendor" {
		t.Fatal("RFP event lost review context")
	}
}
