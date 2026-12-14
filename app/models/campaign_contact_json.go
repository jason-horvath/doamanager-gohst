package models

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Each item replaces one complete role vector. Reject incomplete JSON rather
// than interpreting an omitted responsibility as an instruction to clear it.
func (c *CampaignContactChange) UnmarshalJSON(data []byte) error {
	type plain CampaignContactChange
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	invalid := errors.New("send contact_id, revision and all four boolean responsibility values")
	if len(fields) != 3 || len(fields["contact_id"]) == 0 || len(fields["revision"]) == 0 || bytes.Equal(bytes.TrimSpace(fields["revision"]), []byte("null")) {
		return invalid
	}
	var roles map[string]json.RawMessage
	if err := json.Unmarshal(fields["roles"], &roles); err != nil || len(roles) != 4 {
		return invalid
	}
	for _, f := range CampaignContactRoleFields() {
		var v *bool
		if json.Unmarshal(roles[f.Key], &v) != nil || v == nil {
			return invalid
		}
	}
	*c = CampaignContactChange(value)
	return nil
}
