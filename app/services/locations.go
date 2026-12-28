package services

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"gohst/app/grid"
	"gohst/app/locations"
	"gohst/app/models"
	"io"
	"strings"
)

type LocationsRepository interface {
	Workspace(context.Context, models.StaffProfile, int64, locations.Query) (locations.Workspace, error)
	Command(context.Context, models.StaffProfile, int64, locations.Command) (locations.Result, error)
	SaveUpload(context.Context, models.StaffProfile, int64, locations.Command, models.FlightAsset, grid.Book) (locations.Result, error)
	Import(context.Context, models.StaffProfile, int64, int64, int) (locations.Import, error)
	Export(context.Context, models.StaffProfile, int64, int64) ([]locations.Point, error)
}
type LocationWorkbook interface {
	Read(context.Context, string, []byte) (grid.Book, error)
}
type LocationsService struct {
	repo  LocationsRepository
	files DocumentFiles
	book  LocationWorkbook
}

func NewLocationsService(r LocationsRepository, f DocumentFiles, b LocationWorkbook) *LocationsService {
	return &LocationsService{r, f, b}
}
func NormalizeLocations(q locations.Query) (locations.Query, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.PointPage == 0 {
		q.PointPage = 1
	}
	if q.State == "" {
		q.State = "active"
	}
	if q.PointState == "" {
		q.PointState = "active"
	}
	q.Search = strings.TrimSpace(q.Search)
	q.PointSearch = strings.TrimSpace(q.PointSearch)
	if q.Page < 1 || q.Page > 10000 || q.PointPage < 1 || q.PointPage > 10000 || q.ListID < 0 || len(q.Search) > 180 || len(q.PointSearch) > 180 || len(q.Category) > 100 || !oneOf(q.State, "active", "archived", "all") || !oneOf(q.PointState, "active", "archived", "all", "missing", "duplicates") || !oneOf(q.Scope, "", "client", "shared", "unclassified") {
		return q, ErrInvalidFilter
	}
	return q, nil
}
func (s *LocationsService) Workspace(ctx context.Context, a models.StaffProfile, c int64, q locations.Query) (locations.Workspace, error) {
	if !canBrowse(a) {
		return locations.Workspace{}, ErrForbidden
	}
	q, e := NormalizeLocations(q)
	if e != nil {
		return locations.Workspace{}, e
	}
	d, e := s.repo.Workspace(ctx, a, c, q)
	return d, notFound(e)
}
func locationCommandValid(a models.StaffProfile, c int64, cmd locations.Command) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	if c <= 0 || len(cmd.RequestKey) < 12 || len(cmd.RequestKey) > 100 || strings.TrimSpace(cmd.Reason) == "" || len(cmd.Reason) > 1000 || len(cmd.Selection) > 500 {
		return &ValidationError{Fields: map[string]string{"_form": "Supply a change reason and a valid request identifier; select at most 500 locations"}}
	}
	return nil
}
func (s *LocationsService) Command(ctx context.Context, a models.StaffProfile, c int64, cmd locations.Command) (locations.Result, error) {
	if e := locationCommandValid(a, c, cmd); e != nil {
		return locations.Result{}, e
	}
	d, e := s.repo.Command(ctx, a, c, cmd)
	return d, notFound(e)
}
func (s *LocationsService) Upload(ctx context.Context, a models.StaffProfile, c int64, cmd locations.Command, name string, reader io.Reader) (locations.Result, error) {
	if e := locationCommandValid(a, c, cmd); e != nil {
		return locations.Result{}, e
	}
	_, e := s.Workspace(ctx, a, c, locations.Query{ListID: cmd.ListID})
	if e != nil {
		return locations.Result{}, e
	}
	raw, e := io.ReadAll(io.LimitReader(reader, locations.MaxUploadBytes+1))
	if e != nil {
		return locations.Result{}, e
	}
	if len(raw) == 0 || len(raw) > locations.MaxUploadBytes {
		return locations.Result{}, &ValidationError{Fields: map[string]string{"_form": "Upload a nonempty file up to 10 MB"}}
	}
	book, e := s.book.Read(ctx, name, raw)
	if e != nil {
		return locations.Result{}, &ValidationError{Fields: map[string]string{"_form": e.Error()}}
	}
	file, e := s.files.Put(ctx, name, bytes.NewReader(raw))
	if e != nil {
		return locations.Result{}, e
	}
	return s.repo.SaveUpload(ctx, a, c, cmd, file, book)
}
func (s *LocationsService) Import(ctx context.Context, a models.StaffProfile, c, id int64, page int) (locations.Import, error) {
	if !canBrowse(a) {
		return locations.Import{}, ErrForbidden
	}
	if page < 1 || page > 10000 {
		return locations.Import{}, ErrInvalidFilter
	}
	d, e := s.repo.Import(ctx, a, c, id, page)
	return d, notFound(e)
}
func (s *LocationsService) Original(ctx context.Context, a models.StaffProfile, c, id int64) (ActivityAsset, ActivityAssetInfo, error) {
	d, e := s.Import(ctx, a, c, id, 1)
	if e != nil {
		return nil, ActivityAssetInfo{}, e
	}
	return s.files.Open(ctx, d.File.StorageKey)
}
func (s *LocationsService) CSV(ctx context.Context, a models.StaffProfile, c, id int64) ([]byte, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write(locations.Fields)
	if id > 0 {
		points, e := s.repo.Export(ctx, a, c, id)
		if e != nil {
			return nil, notFound(e)
		}
		for _, p := range points {
			v := locations.PointInput(p)
			w.Write([]string{safeCSV(v.Name), safeCSV(v.Number), safeCSV(v.Address), safeCSV(v.City), safeCSV(v.State), safeCSV(v.Postal), safeCSV(v.Country), v.Latitude, v.Longitude, fmt.Sprint(v.Kind), fmt.Sprint(v.MarketID)})
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}
