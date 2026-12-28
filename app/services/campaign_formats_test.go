package services

import (
	"gohst/app/models"
	"slices"
	"strings"
	"testing"
)

func TestNormalizeFormatCommand(t *testing.T) {
	c := models.CampaignFormatCommand{Action: "preview", Proof: strings.Repeat("a", 64), IDs: []int64{3, 1, 3}, Reason: "  Correct requested media  "}
	got, e := NormalizeFormatCommand(c)
	if e != nil || !slices.Equal(got.IDs, []int64{1, 3}) || got.Reason != "Correct requested media" {
		t.Fatal(got, e)
	}
	for _, change := range []func(*models.CampaignFormatCommand){func(c *models.CampaignFormatCommand) { c.Reason = " " }, func(c *models.CampaignFormatCommand) { c.Reason = "bad\x00" }, func(c *models.CampaignFormatCommand) { c.Reason = strings.Repeat("é", 251) }, func(c *models.CampaignFormatCommand) { c.IDs = []int64{0} }, func(c *models.CampaignFormatCommand) { c.Action = "delete" }, func(c *models.CampaignFormatCommand) { c.Revision = -1 }, func(c *models.CampaignFormatCommand) { c.Proof = "" }} {
		v := c
		change(&v)
		if _, e := NormalizeFormatCommand(v); e == nil {
			t.Fatal("invalid command accepted", v)
		}
	}
	c.IDs = nil
	if v, e := NormalizeFormatCommand(c); e != nil || v.IDs == nil {
		t.Fatal("explicit any-format selection", v, e)
	}
}
