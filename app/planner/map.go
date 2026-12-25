package planner

import (
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/proximity"
)

type MapPreferences struct {
	Eligibility string   `json:"eligibility"`
	History     bool     `json:"history"`
	Scope       string   `json:"scope"`
	Layers      []string `json:"layers"`
	Anchors     bool     `json:"anchors"`
	Rings       bool     `json:"rings"`
	Selection   string   `json:"selection"`
}

var MapLayers = []string{"overlap", "checked", "active", "unused", "candidate", "blocked", "context"}

func NormalizeMapPreferences(p *MapPreferences) error {
	if p == nil {
		return nil
	}
	if p.Eligibility == "" {
		p.Eligibility = "all"
	}
	if p.Eligibility != "all" && p.Eligibility != "eligible" && p.Eligibility != "blocked" {
		return errors.New("invalid map eligibility")
	}
	if p.Scope == "" {
		p.Scope = "all"
	}
	if p.Selection == "" {
		p.Selection = "add"
	}
	if p.Scope != "all" && p.Scope != "filtered" && p.Scope != "checked" && p.Scope != "recommended" {
		return errors.New("invalid map scope")
	}
	if p.Selection != "add" && p.Selection != "replace" {
		return errors.New("invalid map selection mode")
	}
	if p.Layers == nil {
		p.Layers = append([]string{}, MapLayers...)
	}
	if len(p.Layers) > len(MapLayers) {
		return errors.New("too many map layers")
	}
	seen := map[string]bool{}
	for _, v := range p.Layers {
		valid := false
		for _, key := range MapLayers {
			valid = valid || v == key
		}
		if !valid || seen[v] {
			return errors.New("invalid map layer")
		}
		seen[v] = true
	}
	return nil
}

type MapBoard struct {
	ID             int64    `json:"id"`
	Number         string   `json:"number"`
	Name           string   `json:"name"`
	Market         string   `json:"market"`
	Vendor         string   `json:"vendor"`
	Digital        bool     `json:"digital"`
	Latitude       *float64 `json:"latitude"`
	Longitude      *float64 `json:"longitude"`
	Candidate      bool     `json:"candidate"`
	Eligible       bool     `json:"eligible"`
	Current        bool     `json:"current"`
	Unused         bool     `json:"unused"`
	Recommended    bool     `json:"recommended"`
	Rank           *int     `json:"rank"`
	Cost           string   `json:"cost"`
	Impressions    *float64 `json:"impressions"`
	PreviousAgency *int64   `json:"previous_agency"`
	PreviousClient *int64   `json:"previous_client"`
	EntryIDs       []int64  `json:"entry_ids"`
}
type MapWorkbench struct {
	BaselineFrozen    bool       `json:"baseline_metadata_frozen"`
	RunID             int64      `json:"run_id"`
	Variant           string     `json:"variant"`
	Fingerprint       string     `json:"fingerprint"`
	SourceID          int64      `json:"source_id"`
	GeographySnapshot int64      `json:"geography_snapshot"`
	GeographyDataset  int64      `json:"geography_dataset"`
	CandidateTotal    int        `json:"candidate_total"`
	ContextTotal      int        `json:"context_total"`
	Unmapped          int        `json:"unmapped"`
	BaselineEntries   int        `json:"baseline_entries"`
	Boards            []MapBoard `json:"boards"`
	AnchorTotal       int        `json:"anchor_total"`
	Anchors           []Anchor   `json:"anchors"`
	Radius            float64    `json:"radius_miles"`
	ProximityRadii    []float64  `json:"proximity_radii"`
	Warnings          []string   `json:"warnings"`
}

func MapCoordinates(b MapBoard) bool {
	return Coordinates(Candidate{Board: models.MediaBoard{Latitude: b.Latitude, Longitude: b.Longitude}})
}

// FocusMapAnchors bounds large frozen overlays without transferring all target
// coordinates. Every anchor still participates in planning; omissions are labelled.
func FocusMapAnchors(out *MapWorkbench) {
	out.AnchorTotal = len(out.Anchors)
	if len(out.Anchors) <= 2000 {
		return
	}
	points := make([]proximity.Point, len(out.Anchors))
	for i, a := range out.Anchors {
		points[i] = proximity.Point{Latitude: a.Latitude, Longitude: a.Longitude}
	}
	tree := proximity.New(points)
	used := map[int]bool{}
	for _, b := range out.Boards {
		if MapCoordinates(b) {
			if i, ok := tree.Nearest(proximity.Point{Latitude: *b.Latitude, Longitude: *b.Longitude}); ok {
				used[i] = true
			}
		}
	}
	anchors := []Anchor{}
	for i, a := range out.Anchors {
		if used[i] {
			anchors = append(anchors, a)
		}
	}
	out.Anchors = anchors
	out.Warnings = append(out.Warnings, fmt.Sprintf("Large target scope: %d frozen anchors participated in planning. This map displays %d nearest anchors used by the visible boards; use Location proximity for complete current-list analysis.", out.AnchorTotal, len(anchors)))
}
