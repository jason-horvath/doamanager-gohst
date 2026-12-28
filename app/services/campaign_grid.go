package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/grid"
	"gohst/app/models"
	"io"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type CampaignGridRepository interface {
	Page(context.Context, models.StaffProfile, int64, int64, int) (models.GridPage, error)
	Source(context.Context, models.StaffProfile, int64, string, int64) (grid.Book, error)
	Create(context.Context, models.StaffProfile, int64, string, models.GridRun) (models.GridRun, error)
	Apply(context.Context, models.StaffProfile, int64, int64, models.GridCommand) (int64, error)
	Job(context.Context, models.StaffProfile, int64, int64, int64) (models.GridJob, error)
	Cancel(context.Context, models.StaffProfile, int64, int64, int64) error
	Claim(context.Context) (models.GridJob, error)
	Alive(context.Context, models.GridJob) error
	Finish(context.Context, models.GridJob, models.FlightAsset, string) error
	Progress(context.Context, models.GridJob, int64) error
	RawRun(context.Context, int64) (models.GridRun, error)
	SaveLayout(context.Context, models.StaffProfile, int64, int64, string, []grid.LayoutField) error
}
type GridWorkbooks interface {
	Read(context.Context, string, []byte) (grid.Book, error)
	Write(context.Context, string, []byte, grid.Sheet, grid.Sheet, grid.Settings) ([]byte, error)
}
type GridWorkbookCapabilities interface{ LegacyDestinationsReady() bool }
type CampaignGridService struct {
	repository CampaignGridRepository
	workbooks  GridWorkbooks
	files      FlightFiles
	advisor    GridAdvisor
}

func NewCampaignGridService(r CampaignGridRepository, w GridWorkbooks, f FlightFiles) *CampaignGridService {
	return &CampaignGridService{repository: r, workbooks: w, files: f}
}
func gridProblem(s string) error { return &ValidationError{Fields: map[string]string{"grid": s}} }
func (s *CampaignGridService) Page(ctx context.Context, a models.StaffProfile, c, id int64, hp int) (models.GridPage, error) {
	var d models.GridPage
	if !canBrowse(a) {
		return d, ErrForbidden
	}
	if c <= 0 || id < 0 || hp < 1 || hp > 1000000 {
		return d, ErrInvalidFilter
	}
	d, e := s.repository.Page(ctx, a, c, id, hp)
	if e != nil {
		return d, notFound(e)
	}
	if d.Run != nil {
		r := d.Run
		o := r.Settings
		if e = grid.Validate(r.Source, r.Destination, o); e == nil {
			src := r.Source.Sheets[o.SourceSheet]
			dst, _ := grid.Destination(r.Destination.Sheets[o.DestinationSheet], o)
			d.Before = src.Rows[:min(20, len(src.Rows))]
			d.After, d.Warnings, e = grid.Transform(src, dst, o, 20)
			d.Warnings = append(d.Warnings, grid.Review(src, o)...)
		}
		if e != nil {
			d.Warnings = append(d.Warnings, e.Error())
		}
		d.Warnings = append(d.Warnings, r.Source.Warnings...)
		d.Warnings = append(d.Warnings, r.Destination.Warnings...)
	}
	if capabilities, ok := s.workbooks.(GridWorkbookCapabilities); ok {
		d.LegacyDestinationsReady = capabilities.LegacyDestinationsReady()
	}
	if d.Run != nil && oneOf(d.Run.Destination.Format, "xls", "ods") && !d.LegacyDestinationsReady {
		d.Warnings = append(d.Warnings, "This legacy destination needs the workbook converter for styled XLSX output. Use CSV/TSV output or capture an XLSX destination template.")
	}
	d.AdvisorReady = s.advisor != nil && s.advisor.Ready()
	return d, nil
}
func (s *CampaignGridService) Capture(ctx context.Context, a models.StaffProfile, c int64, key, kind string, vendor int64, sourceName string, sourceBytes []byte, destName string, destBytes []byte) (models.GridRun, error) {
	var run models.GridRun
	if !canBrowse(a) {
		return run, ErrForbidden
	}
	if !noteRequestKey.MatchString(key) || vendor < 0 || !oneOf(kind, "upload", "proposal_media", "proposal_spreadsheet", "inventory", "vendor_inventory") {
		return run, ErrInvalidFilter
	}
	d, e := s.repository.Page(ctx, a, c, 0, 1)
	if e != nil {
		return run, notFound(e)
	}
	if d.Campaign.RowStatus != 1 {
		return run, ErrDeleted
	}
	inspect := func(name string, data []byte) (grid.Book, error) {
		if len(data) == 0 || len(data) > 5<<20 {
			return grid.Book{}, gridProblem("Upload a nonempty workbook up to 5 MB.")
		}
		if !oneOf(strings.ToLower(filepath.Ext(name)), ".csv", ".tsv", ".xlsx", ".xls", ".ods") {
			return grid.Book{}, gridProblem("Use CSV, TSV, XLSX, XLS or ODS.")
		}
		b, err := s.workbooks.Read(ctx, name, data)
		if err != nil {
			return b, gridProblem(err.Error())
		}
		if len(b.Sheets) == 0 {
			return b, gridProblem("The workbook contains no worksheets.")
		}
		validSheet := false
		for _, sh := range b.Sheets {
			if len(sh.Headers) > 0 {
				validSheet = true
			}
			if len(sh.Rows) > 5000 {
				return b, gridProblem("Use worksheets with headers and at most 5,000 data rows.")
			}
		}
		if !validSheet {
			return b, gridProblem("The workbook has no worksheet headers.")
		}
		return b, nil
	}
	run.Destination, e = inspect(destName, destBytes)
	if e != nil {
		return run, e
	}
	if kind == "upload" {
		run.Source, e = inspect(sourceName, sourceBytes)
	} else {
		if kind == "vendor_inventory" && vendor <= 0 {
			return run, gridProblem("Choose an eligible vendor.")
		}
		if kind != "vendor_inventory" {
			vendor = 0
		}
		run.Source, e = s.repository.Source(ctx, a, c, kind, vendor)
		sourceName = kind + ".json"
		sourceBytes, _ = json.Marshal(run.Source)
	}
	if e != nil {
		return run, notFound(e)
	}
	if len(run.Source.Sheets) == 0 || len(run.Source.Sheets[grid.Preferred(run.Source)].Rows) == 0 {
		return run, gridProblem("This source has no exportable rows. Choose another source or add campaign media first.")
	}
	sf, e := s.files.Put(ctx, sourceName, bytes.NewReader(sourceBytes))
	if e != nil {
		return run, e
	}
	df, e := s.files.Put(ctx, destName, bytes.NewReader(destBytes))
	if e != nil {
		return run, e
	}
	run.SourceKind = kind
	run.VendorID = vendor
	run.SourceName = sf.Name
	run.SourceKey = sf.StorageKey
	run.SourceDigest = sf.Digest
	run.DestinationName = df.Name
	run.DestinationKey = df.StorageKey
	run.DestinationDigest = df.Digest
	run.Settings = grid.Settings{SourceSheet: grid.Preferred(run.Source), DestinationSheet: grid.Preferred(run.Destination), Format: "xlsx"}
	src := run.Source.Sheets[run.Settings.SourceSheet]
	dst := run.Destination.Sheets[run.Settings.DestinationSheet]
	run.Settings.Mappings = grid.Propose(src, dst, nil)
	run.Settings.Aliases = grid.AliasesFor(run.Settings.Mappings, src)
	return s.repository.Create(ctx, a, c, key, run)
}
func (s *CampaignGridService) Apply(ctx context.Context, a models.StaffProfile, c, id int64, cmd models.GridCommand) (int64, error) {
	if !canBrowse(a) {
		return 0, ErrForbidden
	}
	if !noteRequestKey.MatchString(cmd.RequestKey) || cmd.Revision < 1 {
		return 0, ErrInvalidFilter
	}
	d, e := s.repository.Page(ctx, a, c, id, 1)
	if e != nil {
		return 0, notFound(e)
	}
	if d.Run == nil {
		return 0, ErrNotFound
	}
	r := d.Run
	if cmd.Action == "archive-template" || cmd.Action == "restore-template" {
		cmd.Settings = r.Settings
	}
	if cmd.Settings.SourceSheet < 0 || cmd.Settings.SourceSheet >= len(r.Source.Sheets) || cmd.Settings.DestinationSheet < 0 || cmd.Settings.DestinationSheet >= len(r.Destination.Sheets) {
		return 0, ErrInvalidFilter
	}
	if cmd.Action == "reprofile" {
		if cmd.Settings.SourceSheet < 0 || cmd.Settings.SourceSheet >= len(r.Source.Sheets) || cmd.Settings.DestinationSheet < 0 || cmd.Settings.DestinationSheet >= len(r.Destination.Sheets) {
			return 0, ErrInvalidFilter
		}
		src := r.Source.Sheets[cmd.Settings.SourceSheet]
		dst := r.Destination.Sheets[cmd.Settings.DestinationSheet]
		cmd.Settings.Mappings = grid.Propose(src, dst, nil)
		cmd.Settings.Aliases = grid.AliasesFor(cmd.Settings.Mappings, src)
		cmd.Action = "save"
	}
	if !oneOf(cmd.Action, "save", "suggest", "add-columns", "save-template", "use-template", "use-legacy-template", "archive-template", "restore-template", "export") {
		return 0, ErrInvalidFilter
	}
	if cmd.Action == "suggest" {
		if s.advisor == nil || !s.advisor.Ready() {
			return 0, gridProblem("Mapping assistance is not configured.")
		}
		if r.Revision != cmd.Revision {
			return 0, ErrConflict
		}
		source := r.Source.Sheets[cmd.Settings.SourceSheet]
		destination, _ := grid.Destination(r.Destination.Sheets[cmd.Settings.DestinationSheet], cmd.Settings)
		advice, err := s.advisor.Suggest(ctx, grid.Sample(source, 3), grid.Sample(destination, 3))
		if err != nil {
			return 0, gridProblem(err.Error())
		}
		if len(advice.Mappings) > 180 || len(advice.Aliases) > 1000 {
			return 0, gridProblem("The mapping advice exceeded the review limit.")
		}
		existing := map[string]bool{}
		for _, m := range cmd.Settings.Mappings {
			existing[m.Destination] = true
		}
		for _, m := range advice.Mappings {
			if existing[m.Destination] {
				continue
			}
			m.Approved = false
			m.Origin = "assisted_suggestion"
			cmd.Settings.Mappings = append(cmd.Settings.Mappings, m)
			existing[m.Destination] = true
		}
		for _, a := range advice.Aliases {
			a.Approved = false
			cmd.Settings.Aliases = append(cmd.Settings.Aliases, a)
		}
		cmd.Action = "save"
	}
	if cmd.Action == "add-columns" {
		dst, err := grid.Destination(r.Destination.Sheets[cmd.Settings.DestinationSheet], cmd.Settings)
		if err != nil {
			return 0, gridProblem(err.Error())
		}
		src := r.Source.Sheets[cmd.Settings.SourceSheet]
		proposed := grid.Propose(src, dst, nil)
		existing := map[string]bool{}
		for _, m := range cmd.Settings.Mappings {
			existing[m.Destination] = true
		}
		for _, m := range proposed {
			if !existing[m.Destination] {
				cmd.Settings.Mappings = append(cmd.Settings.Mappings, m)
			}
		}
		cmd.Action = "save"
	}
	if cmd.Action == "archive-template" || cmd.Action == "restore-template" {
		cmd.Settings = r.Settings
	}
	if e = grid.Validate(r.Source, r.Destination, cmd.Settings); e != nil {
		return 0, gridProblem(e.Error())
	}
	if cmd.Action == "export" {
		if cmd.Settings.Format == "xlsx" && oneOf(r.Destination.Format, "xls", "ods") {
			capabilities, ok := s.workbooks.(GridWorkbookCapabilities)
			if !ok || !capabilities.LegacyDestinationsReady() {
				return 0, gridProblem("Styled XLS/ODS destination exports need the configured converter. Choose CSV/TSV output or capture an XLSX destination template.")
			}
		}

		source := r.Source.Sheets[cmd.Settings.SourceSheet]
		destination, _ := grid.Destination(r.Destination.Sheets[cmd.Settings.DestinationSheet], cmd.Settings)
		if _, _, err := grid.Transform(source, destination, cmd.Settings, 1); err != nil {
			return 0, gridProblem(err.Error())
		}

		if !grid.HasMapping(cmd.Settings) {
			return 0, gridProblem("Map and review at least one destination column before exporting.")
		}
	}
	if cmd.Action == "save-template" && (len(strings.TrimSpace(cmd.Name)) == 0 || len(cmd.Name) > 160) {
		return 0, gridProblem("Give the mapping template a name up to 160 characters.")
	}
	return s.repository.Apply(ctx, a, c, id, cmd)
}
func (s *CampaignGridService) Job(ctx context.Context, a models.StaffProfile, c, run, id int64) (models.GridJob, error) {
	if !canBrowse(a) {
		return models.GridJob{}, ErrForbidden
	}
	j, e := s.repository.Job(ctx, a, c, run, id)
	return j, notFound(e)
}
func (s *CampaignGridService) Cancel(ctx context.Context, a models.StaffProfile, c, run, id int64) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	return notFound(s.repository.Cancel(ctx, a, c, run, id))
}
func (s *CampaignGridService) Download(ctx context.Context, a models.StaffProfile, c, run, id int64) (models.FlightAsset, ActivityAsset, ActivityAssetInfo, error) {
	j, e := s.Job(ctx, a, c, run, id)
	if e != nil {
		return models.FlightAsset{}, nil, ActivityAssetInfo{}, e
	}
	if j.State != "ready" {
		return j.Asset, nil, ActivityAssetInfo{}, ErrConflict
	}
	f, info, e := s.verified(ctx, j.Key, j.Asset.Digest)
	return j.Asset, f, info, e
}
func (s *CampaignGridService) Original(ctx context.Context, a models.StaffProfile, c, run int64, which string) (string, ActivityAsset, ActivityAssetInfo, error) {
	d, e := s.Page(ctx, a, c, run, 1)
	if e != nil {
		return "", nil, ActivityAssetInfo{}, e
	}
	if d.Run == nil {
		return "", nil, ActivityAssetInfo{}, ErrNotFound
	}
	r := d.Run
	key, digest, name := r.SourceKey, r.SourceDigest, r.SourceName
	if which == "destination" {
		key, digest, name = r.DestinationKey, r.DestinationDigest, r.DestinationName
	} else if which != "source" {
		return "", nil, ActivityAssetInfo{}, ErrNotFound
	}
	f, info, e := s.verified(ctx, key, digest)
	return name, f, info, e
}
func (s *CampaignGridService) verified(ctx context.Context, key, digest string) (ActivityAsset, ActivityAssetInfo, error) {
	f, info, e := s.files.Open(ctx, key)
	if e != nil {
		return nil, info, ErrNotFound
	}
	h := sha256.New()
	_, e = io.Copy(h, f)
	if e != nil || hex.EncodeToString(h.Sum(nil)) != digest {
		f.Close()
		return nil, info, ErrNotFound
	}
	_, e = f.Seek(0, 0)
	if e != nil {
		f.Close()
		return nil, info, e
	}
	return f, info, nil
}
func (s *CampaignGridService) Run(ctx context.Context) {
	tick := time.NewTicker(time.Second * 2)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_ = s.ProcessOne(ctx)
		}
	}
}
func (s *CampaignGridService) ProcessOne(ctx context.Context) (result error) {
	j, e := s.repository.Claim(ctx)
	if e != nil {
		return e
	}
	fail := func(message string) error { return s.repository.Finish(ctx, j, models.FlightAsset{}, message) }
	defer func() {
		if recover() != nil {
			_ = fail("Workbook processing stopped. Retry the captured source.")
			result = errors.New("grid worker panic")
		}
	}()
	work, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	if e = s.repository.Alive(work, j); e != nil {
		_ = fail("The requesting account is no longer authorized.")
		return e
	}
	run, e := s.repository.RawRun(work, j.RunID)
	if e != nil {
		_ = fail("The captured source could not be read.")
		return e
	}
	if e = grid.Validate(run.Source, run.Destination, j.Settings); e != nil {
		_ = fail("The captured mapping is invalid.")
		return e
	}
	f, _, e := s.verified(work, run.DestinationKey, run.DestinationDigest)
	if e != nil {
		_ = fail("The original template is unavailable or its checksum changed.")
		return e
	}
	raw, e := io.ReadAll(f)
	f.Close()
	if e != nil {
		_ = fail("The template could not be read.")
		return e
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-work.Done():
				return
			case <-t.C:
				if err := s.repository.Alive(work, j); err != nil {
					cancel()
					return
				}
			}
		}
	}()
	destination, _ := grid.Destination(run.Destination.Sheets[j.Settings.DestinationSheet], j.Settings)
	bytesOut, e := s.workbooks.Write(work, run.DestinationName, raw, run.Source.Sheets[j.Settings.SourceSheet], destination, j.Settings)
	if e != nil {
		_ = fail(e.Error())
		return e
	}
	if e = s.repository.Progress(work, j, j.Total*9/10); e != nil {
		return e
	}
	asset, e := s.files.Put(work, fmt.Sprintf("proposal-%d-grid-%d.%s", run.CampaignID, j.ID, j.Format), bytes.NewReader(bytesOut))
	if e != nil {
		_ = fail("The workbook could not be saved. Retry this snapshot.")
		return e
	}
	if e = s.repository.Alive(work, j); e != nil {
		_ = fail("The export was cancelled or authorization changed.")
		return e
	}
	return s.repository.Finish(work, j, asset, "")
}

func (s *CampaignGridService) SaveLayout(ctx context.Context, a models.StaffProfile, c, revision int64, key string, fields []grid.LayoutField) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	if !noteRequestKey.MatchString(key) || revision < 0 {
		return ErrInvalidFilter
	}
	d, e := s.repository.Page(ctx, a, c, 0, 1)
	if e != nil {
		return notFound(e)
	}
	allowed := map[string]bool{}
	for _, f := range d.LayoutCatalog {
		allowed[f.Key] = true
	}
	seen := map[string]bool{}
	orders := map[float64]bool{}
	if len(fields) > 180 {
		return gridProblem("Select up to 180 Campaign Fields.")
	}
	for _, f := range fields {
		if !allowed[f.Key] || seen[f.Key] || orders[f.Order] || f.Order < 1 || f.Order > 10000 || math.Trunc(f.Order) != f.Order || len(strings.TrimSpace(f.Label)) == 0 || len(f.Label) > 255 {
			return gridProblem("Use unique field positions and a nonempty label up to 255 characters.")
		}
		seen[f.Key] = true
		orders[f.Order] = true
	}
	sort.SliceStable(fields, func(i, j int) bool { return fields[i].Order < fields[j].Order })
	return notFound(s.repository.SaveLayout(ctx, a, c, revision, key, fields))
}
