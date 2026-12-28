package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"math"
	"testing"
)

func TestGeographyValidation(t *testing.T) {
	base := models.GeographyQuery{SnapshotID: 1, DatasetID: 2, Mode: "shapes", Kind: "zip", Codes: []string{"00501", "00501"}, BorderMiles: 2}
	q, e := geographyQuery(base)
	if e != nil || len(q.Codes) != 1 || q.Codes[0] != "00501" {
		t.Fatal(q, e)
	}
	cases := []models.GeographyQuery{}
	for _, code := range []string{"501", "0050a", "00501\x00"} {
		q := base
		q.Codes = []string{code}
		cases = append(cases, q)
	}
	for _, value := range []float64{-1, 11, math.NaN(), math.Inf(1)} {
		q := base
		q.BorderMiles = value
		cases = append(cases, q)
	}
	q = base
	q.SnapshotID = 0
	cases = append(cases, q)
	q = base
	q.Codes = nil
	cases = append(cases, q)
	q = base
	q.Mode = "classify"
	cases = append(cases, q)
	q = base
	q.Kind = "market"
	q.Mode = "union"
	cases = append(cases, q)
	q = base
	q.Bounds = &models.GeographyBounds{West: -181, East: 170, South: 30, North: 40}
	cases = append(cases, q)
	for i, q := range cases {
		if _, e := geographyQuery(q); e == nil {
			t.Fatalf("invalid query %d accepted %+v", i, q)
		}
	}
	q = base
	q.Codes = nil
	q.Bounds = &models.GeographyBounds{West: 170, East: -170, South: -40, North: 40}
	if _, e = geographyQuery(q); e != nil {
		t.Fatal("valid antimeridian viewport", e)
	}
}

func TestGeographyBatchValidation(t *testing.T) {
	s := NewGeographyService(nil)
	a := models.StaffProfile{ID: 1, Role: "admin"}
	base := models.GeographyBatch{SnapshotID: 1, DatasetID: 2, Codes: []string{"00501"}}
	for _, points := range [][]models.GeographyPoint{nil, {{ID: 0}}, {{ID: 1}, {ID: 1}}, {{ID: 1, Latitude: 91}}, {{ID: 1, Longitude: math.NaN()}}, make([]models.GeographyPoint, 2001)} {
		b := base
		b.Points = points
		if _, e := s.Classify(context.Background(), a, 1, b); !errors.Is(e, ErrInvalidFilter) {
			t.Fatal("invalid point batch accepted", e)
		}
	}
}
