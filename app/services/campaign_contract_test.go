package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"io"
	"os"
	"testing"
)

type contractReadFixture struct {
	ContractRepository
	record models.ContractRecord
}

func (f contractReadFixture) Preview(context.Context, int64, int64, string) (models.ContractRecord, error) {
	return f.record, nil
}
func (f contractReadFixture) Detail(context.Context, models.StaffProfile, int64, string, int64, bool) (models.CampaignContracts, error) {
	return models.CampaignContracts{Detail: f.record}, nil
}

type missingContractFiles struct{}

func (missingContractFiles) Put(context.Context, string, io.Reader) (models.FlightAsset, error) {
	return models.FlightAsset{}, os.ErrNotExist
}
func (missingContractFiles) Open(context.Context, string) (ActivityAsset, ActivityAssetInfo, error) {
	return nil, ActivityAssetInfo{}, os.ErrNotExist
}
func TestUnavailableSupportingFileBlocksNewAgreement(t *testing.T) {
	r := models.ContractRecord{Kind: "vendor", ID: 1, CampaignID: 2, PartyID: 3, Revision: 1, Phase: "draft", Values: map[string]string{"inputHash": "input"}, Attachments: []models.ContractRecord{{Kind: "attachment", Values: map[string]string{"docName": "Required original", "document": "documents/missing.pdf"}}}}
	s := NewContractService(contractReadFixture{record: r}).WithFiles(missingContractFiles{})
	a := models.StaffProfile{ID: 1, Role: "admin"}
	p, e := s.Preview(context.Background(), a, 2, 3, "vendor")
	if e != nil || len(p.Warnings) != 1 {
		t.Fatal(p, e)
	}
	for _, action := range []string{"draft", "issue"} {
		_, e = s.Change(context.Background(), a, 2, "vendor", 1, action, models.ContractChange{PartyID: 3, Revision: 1, RequestKey: "contract-file-request-0001", Initials: "AS", Consent: true, Fingerprint: "input"})
		var invalid *ValidationError
		if !errors.As(e, &invalid) {
			t.Fatal("missing file did not stop "+action, e)
		}
	}
}
func TestRecordedDocumentVersionExcludesLaterSignatures(t *testing.T) {
	d := models.CampaignContracts{Detail: models.ContractRecord{Revision: 4}, History: []models.ContractEvent{{Revision: 1, Action: "draft"}, {Revision: 2, Action: "issue"}, {Revision: 3, Action: "vendor-sign"}, {Revision: 4, Action: "cancel"}}}
	old, e := ContractVersion(d, 2)
	if e != nil || old.Detail.Phase != "issued" || len(old.History) != 2 {
		t.Fatal(old, e)
	}
	if len(d.History) != 4 || d.Detail.Revision != 4 {
		t.Fatal("changed later evidence")
	}
	if _, e = ContractVersion(d, 5); !errors.Is(e, ErrNotFound) {
		t.Fatal("future revision invented", e)
	}
}
