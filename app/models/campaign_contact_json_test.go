package models

import (
	"encoding/json"
	"testing"
)

func TestContactSelectionJSONCannotAccidentallyClearOmittedRoles(t *testing.T) {
	for _, body := range []string{
		`{"contact_id":1,"revision":0,"roles":{"availability":true}}`,
		`{"contact_id":1,"revision":0}`,
		`{"contact_id":1,"revision":null,"roles":{"availability":false,"production":false,"contracts":false,"pop":false}}`,
		`{"contact_id":1,"revision":0,"roles":{"availability":false,"production":null,"contracts":false,"pop":false}}`,
	} {
		var c CampaignContactChange
		if json.Unmarshal([]byte(body), &c) == nil {
			t.Fatal("ambiguous responsibility update accepted")
		}
	}
	var clear CampaignContactChange
	if err := json.Unmarshal([]byte(`{"contact_id":1,"revision":0,"roles":{"availability":false,"production":false,"contracts":false,"pop":false}}`), &clear); err != nil || clear.Roles.Any() {
		t.Fatal("explicit clear rejected", err)
	}
}
