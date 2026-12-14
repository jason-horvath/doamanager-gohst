package planner

import "testing"

func TestExplorerFiltersNormalizeAndRejectUnknownInputs(t *testing.T) {
	q, e := NormalizeCardQuery(CardQuery{})
	if e != nil || q.Page != 1 || q.State != "all" || q.Direction != "auto" || q.ZIP != "all" || q.History != "all" || q.Tier != "all" {
		t.Fatal(q, e)
	}
	for _, v := range []CardQuery{{Sort: "rank;drop table planner.cards"}, {Direction: "ASC NULLS FIRST"}, {ZIP: "zip:1234"}, {ZIP: "zip:123456"}, {History: "none_or_missing"}, {State: "actor:1"}, {Tier: "Core"}, {Tier: "tier:"}, {ReviewRevision: func() *int64 { v := int64(-1); return &v }()}} {
		if _, e = NormalizeCardQuery(v); e == nil {
			t.Fatal("Accepted invalid exploration", v)
		}
	}
	for _, tier := range []string{"all", "none", "tier:Core", "tier:none", "tier:all"} {
		if _, e = NormalizeCardQuery(CardQuery{Tier: tier, ZIP: "zip:00101"}); e != nil {
			t.Fatal("Leading zeros or reserved-name tier", e)
		}
	}
}
