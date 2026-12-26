package commercial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type RowDifference struct{ Identity, Summary string }
type GroupDifference struct {
	Key, Label                             string
	Before, After, Added, Removed, Changed int
	Samples                                []RowDifference
}

// Compare examines all captured rows but returns at most 25 samples per group.
// Payloads stay on the server; the page never receives thousands of JSON rows.
func Compare(before, after Version) []GroupDifference {
	old := map[string]json.RawMessage{}
	next := map[string]json.RawMessage{}
	if json.Unmarshal(before.Payload, &old) != nil || json.Unmarshal(after.Payload, &next) != nil {
		return nil
	}
	out := []GroupDifference{}
	for _, g := range []struct{ key, label string }{{"formats", "Requested formats"}, {"markets", "Requested market rows"}, {"audiences", "Audience tabs"}, {"locations", "Linked location libraries"}, {"media", "Media planning rows"}, {"details", "Rate-detail rows"}, {"flights", "Flights / creative records"}, {"exclusions", "Board exclusions"}, {"contacts", "Contact roles"}, {"layout", "Ordered Campaign Fields"}} {
		a, b := capturedRows(old[g.key]), capturedRows(next[g.key])
		d := GroupDifference{Key: g.key, Label: g.label, Before: len(a), After: len(b), Samples: []RowDifference{}}
		am, bm := indexRows(g.key, a), indexRows(g.key, b)
		keys := []string{}
		for k := range am {
			keys = append(keys, k)
		}
		for k := range bm {
			if _, ok := am[k]; !ok {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, key := range keys {
			x, was := am[key]
			y, now := bm[key]
			summary := ""
			switch {
			case !was:
				d.Added++
				summary = "Added"
			case !now:
				d.Removed++
				summary = "Removed"
			case !bytes.Equal(x, y):
				d.Changed++
				summary = changedColumns(x, y)
			}
			if summary != "" && len(d.Samples) < 25 {
				d.Samples = append(d.Samples, RowDifference{Identity: key, Summary: summary})
			}
		}
		out = append(out, d)
	}
	return out
}
func capturedRows(raw json.RawMessage) []json.RawMessage {
	var rows []json.RawMessage
	_ = json.Unmarshal(raw, &rows)
	return rows
}
func indexRows(kind string, rows []json.RawMessage) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	occurrences := map[string]int{}
	for i, row := range rows {
		var fields map[string]json.RawMessage
		key := string(row)
		if json.Unmarshal(row, &fields) == nil && fields != nil {
			key = text(fields["id"])
			switch kind {
			case "locations":
				key = text(fields["role"]) + ":" + text(fields["list_id"])
			case "audiences":
				key = "Audience " + text(fields["demoId"]) + " / sex " + text(fields["sex"])
			case "layout":
				key = text(fields["key"])
			case "flights":
				key = text(fields["kind"]) + ":" + key
			}
			if key == "" {
				key = strconv.Itoa(i + 1)
			}
		}
		n := occurrences[key]
		occurrences[key]++
		if n > 0 {
			key += fmt.Sprintf(" (occurrence %d)", n+1)
		}
		out[key] = row
	}
	return out
}
func text(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	if string(v) == "null" {
		return ""
	}
	return string(v)
}
func changedColumns(before, after json.RawMessage) string {
	a, b := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if json.Unmarshal(before, &a) != nil || json.Unmarshal(after, &b) != nil {
		return "Value changed"
	}
	keys := []string{}
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	labels := []string{}
	for _, k := range keys {
		if bytes.Equal(a[k], b[k]) {
			continue
		}
		if k == "data" {
			nested := changedColumns(a[k], b[k])
			labels = append(labels, "Values: "+nested)
		} else {
			labels = append(labels, k)
		}
		if len(labels) >= 8 {
			break
		}
	}
	return strings.Join(labels, ", ")
}
