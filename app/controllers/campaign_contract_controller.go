package controllers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/contracts"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
)

type CampaignContractController struct {
	*AppController
	accounts  *services.AccountService
	contracts *services.ContractService
	files     services.ContractFiles
	pdf       services.ContractPDF
	vendor    bool
	workbook  services.ContractWorkbook
}

func NewCampaignContractController(a *services.AccountService, s *services.ContractService, f services.ContractFiles, p services.ContractPDF, vendor bool) *CampaignContractController {
	c := &CampaignContractController{AppController: NewAppController(), accounts: a, contracts: s, files: f, pdf: p, vendor: vendor}
	if vendor {
		c.View.SetLayout("layouts/portal")
	} else {
		c.SetWorkspaceLayout()
	}
	return c
}
func (c *CampaignContractController) WithWorkbook(b services.ContractWorkbook) *CampaignContractController {
	c.workbook = b
	return c
}
func (c *CampaignContractController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/contracts"
		if c.vendor {
			base = prefix + "/portal/companies/{companyID}/contracts"
		}
		m.HandleFunc("GET "+base, c.Index)
		m.HandleFunc("GET "+base+"/{kind}/{recordID}", c.Detail)
		m.HandleFunc("GET "+base+"/{kind}/{recordID}/source", c.Source)
		m.HandleFunc("GET "+base+"/{kind}/{recordID}/print", c.Print)
		m.HandleFunc("GET "+base+"/{kind}/{recordID}/pdf", c.PDF)
		if c.vendor {
			m.HandleFunc("POST "+base+"/{kind}/{recordID}/vendor-sign", c.Change)
		} else {
			m.HandleFunc("POST "+base+"/{kind}/{recordID}/sort-pdf", c.SortedPDF)
			m.HandleFunc("GET "+base+"/{kind}/{recordID}/history", c.PreparationHistory)
			m.HandleFunc("GET "+base+"/{kind}/preview", c.Preview)
			m.HandleFunc("GET "+base+"/{kind}/new", c.Form)
			m.HandleFunc("GET "+base+"/{kind}/{recordID}/edit", c.Form)
			m.HandleFunc("POST "+base+"/{kind}/{action}", c.Change)
			m.HandleFunc("POST "+base+"/{kind}/{recordID}/{action}", c.Change)
			m.HandleFunc("GET "+base+"/files/{assetID}/download", c.File)
			m.HandleFunc("GET "+base+"/attachments/{recordID}/file", c.LegacyFile)
		}
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(18<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func contractPathID(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.PathValue("recordID"), 10, 64)
	return n
}
func contractParty(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get("party_id"), 10, 64)
	if r.PathValue("companyID") != "" {
		n = companyPathID(r)
	}
	return n
}
func contractKey() string {
	var b [24]byte
	if _, e := rand.Read(b[:]); e != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
func (c *CampaignContractController) actor(w http.ResponseWriter, r *http.Request) (models.StaffProfile, bool) {
	if !c.vendor {
		return c.staff(w, r, c.accounts, isAPI(r))
	}
	a, ok := c.signedIn(w, r, c.accounts, isAPI(r))
	if ok && a.Role != "vendor" {
		c.failure(w, r, services.ErrForbidden)
		return a, false
	}
	return a, ok
}
func (c *CampaignContractController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q, page, e := rfpQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.contracts.List(r.Context(), a, pathID(r), contractParty(r), r.URL.Query().Get("state"), q, page, c.vendor)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignContractsPage(d, c.vendor))
}
func (c *CampaignContractController) load(w http.ResponseWriter, r *http.Request) (models.CampaignContracts, bool) {
	a, ok := c.actor(w, r)
	if !ok {
		return models.CampaignContracts{}, false
	}
	d, e := c.contracts.Detail(r.Context(), a, pathID(r), r.PathValue("kind"), contractPathID(r), c.vendor)
	if e != nil {
		c.failure(w, r, e)
		return d, false
	}
	if c.vendor && d.Detail.PartyID != companyPathID(r) {
		c.failure(w, r, services.ErrForbidden)
		return d, false
	}
	mode := r.URL.Query().Get("unit_format")
	if mode == "" {
		mode = "both"
	}
	if c.vendor {
		mode = "vendor"
	}
	if mode != "both" && mode != "vendor" && mode != "internal" {
		c.failure(w, r, services.ErrInvalidFilter)
		return d, false
	}
	d.UnitFormat = mode
	return d, true
}
func (c *CampaignContractController) Detail(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("kind") != "vendor" && r.PathValue("kind") != "agency" {
		c.PreparationHistory(w, r)
		return
	}
	d, ok := c.load(w, r)
	if !ok {
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignContractDetailPage(d, c.vendor, nil))
}
func (c *CampaignContractController) Preview(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	v, e := c.contracts.Preview(r.Context(), a, pathID(r), contractParty(r), r.PathValue("kind"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.contracts.List(r.Context(), a, pathID(r), contractParty(r), "current", "", 1, false)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d.Preview = v
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": v})
		return
	}
	c.Render(w, r, pages.CampaignContractPreviewPage(d, contractKey(), nil))
}
func (c *CampaignContractController) Form(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	if len(models.ContractFields(r.PathValue("kind"))) == 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	d, e := c.contracts.List(r.Context(), a, pathID(r), contractParty(r), "all", "", 1, false)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	v := models.ContractRecord{Kind: r.PathValue("kind"), CampaignID: pathID(r), PartyID: contractParty(r), Values: map[string]string{"quantity": "1", "periods": "1", "periodCost": "0", "clientPeriodCost": "0", "noteType": "1"}}
	if contractPathID(r) > 0 {
		found := false
		for _, record := range d.Records {
			if record.ID == contractPathID(r) && record.Kind == v.Kind {
				v = record
				found = true
			}
		}
		if !found {
			c.failure(w, r, services.ErrNotFound)
			return
		}
	}
	c.Render(w, r, pages.CampaignContractFormPage(d.Campaign, v, models.ContractChange{PartyID: v.PartyID, Revision: v.Revision, RequestKey: contractKey(), Fields: v.Values}, nil, d.Options))
}
func (c *CampaignContractController) Change(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var change models.ContractChange
	action := r.PathValue("action")
	if c.vendor {
		action = "vendor-sign"
	}
	kind := r.PathValue("kind")
	campaign := pathID(r)
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if e := r.ParseMultipartForm(1 << 20); e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			defer r.MultipartForm.RemoveAll()
		} else if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change = models.ContractChange{PartyID: parseVendorRevision(r.PostForm.Get("party_id")), Revision: parseVendorRevision(r.PostForm.Get("revision")), RequestKey: r.PostForm.Get("request_key"), Fingerprint: r.PostForm.Get("fingerprint"), Consent: r.PostForm.Get("consent") == "1", TermsConsent: r.PostForm.Get("terms_consent") == "1", Initials: r.PostForm.Get("initials"), Reason: r.PostForm.Get("reason"), Fields: map[string]string{}}
		for _, f := range models.ContractFields(kind) {
			change.Fields[f.Key] = r.PostForm.Get(f.Key)
		}
		if action == "select" {
			change.Fields["profileId"] = r.PostForm.Get("profileId")
		}
		if action == "external-sign" {
			change.Fields["assetId"] = r.PostForm.Get("assetId")
		}
		if kind == "attachment" || action == "external-sign" {
			f, header, e := r.FormFile("file")
			if e == nil {
				defer f.Close()
				asset, err := c.files.Put(r.Context(), header.Filename, f)
				if err != nil {
					c.contractFailure(w, r, a, change, contractValidation(err.Error()))
					return
				}
				if !strings.HasPrefix(asset.MIME, "image/") && asset.MIME != "application/pdf" {
					c.contractFailure(w, r, a, change, contractValidation("Upload a PDF or an image for a contract attachment."))
					return
				}
				asset, err = c.contracts.AddAsset(r.Context(), a, campaign, asset)
				if err != nil {
					c.failure(w, r, err)
					return
				}
				change.Fields["assetId"] = strconv.FormatInt(asset.ID, 10)
			}
		}
	}
	if c.vendor {
		d, loaded := c.load(w, r)
		if !loaded {
			return
		}
		campaign = d.Campaign.ID
		change.PartyID = d.Detail.PartyID
	}
	if !isAPI(r) {
		change.ExpectedSelectionID = parseVendorRevision(r.PostForm.Get("expected_selection_id"))
	}
	change.IP, _, _ = net.SplitHostPort(r.RemoteAddr)
	v, e := c.contracts.Change(r.Context(), a, campaign, kind, contractPathID(r), action, change)
	if e != nil {
		c.contractFailure(w, r, a, change, e)
		return
	}

	if v.Kind == "vendor" || v.Kind == "agency" {
		d, err := c.contracts.Detail(r.Context(), a, campaign, v.Kind, v.ID, c.vendor)
		if err == nil {
			d, err = services.ContractVersion(d, v.Revision)
			if err == nil {
				_, err = c.documentPDF(r.Context(), a, d)
			}
		}
		if err != nil {
			slog.Error("agreement PDF preservation pending", "kind", v.Kind, "record_id", v.ID, "revision", v.Revision, "error", err)
			session.FromContext(r.Context()).SetFlash("warning", "Agreement changes are saved. PDF generation needs another attempt; use Download PDF to retry.")
		}
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": v})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Contract changes saved.")
	url := fmt.Sprintf("/campaigns/%d/contracts?party_id=%d", campaign, v.PartyID)
	if v.Kind == "vendor" || v.Kind == "agency" {
		url = fmt.Sprintf("/campaigns/%d/contracts/%s/%d", campaign, v.Kind, v.ID)
	}
	if c.vendor {
		url = fmt.Sprintf("/portal/companies/%d/contracts/vendor/%d", v.PartyID, v.ID)
	}
	c.Redirect(w, r, url, 303)
}
func contractValidation(message string) error {
	return &services.ValidationError{Fields: map[string]string{"_form": message}}
}
func (c *CampaignContractController) contractFailure(w http.ResponseWriter, r *http.Request, a models.StaffProfile, change models.ContractChange, e error) {
	var invalid *services.ValidationError
	status := 422
	if errors.Is(e, services.ErrConflict) && (r.PathValue("action") == "create" || r.PathValue("action") == "update") {
		status = 409
		invalid = &services.ValidationError{Fields: map[string]string{"_form": "This record changed. Your entries are kept below. Review the current version before saving again."}}
	} else if !errors.As(e, &invalid) {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, status, map[string]any{"error": invalid.Error(), "fields": invalid.Fields})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if r.PathValue("action") == "create" || r.PathValue("action") == "update" {
		d, err := c.contracts.List(r.Context(), a, pathID(r), change.PartyID, "all", "", 1, false)
		if err == nil {
			v := models.ContractRecord{Kind: r.PathValue("kind"), ID: contractPathID(r), CampaignID: pathID(r), PartyID: change.PartyID, Revision: change.Revision, Values: change.Fields}
			c.Render(w, r, pages.CampaignContractFormPage(d.Campaign, v, change, invalid.Fields, d.Options))
			return
		}
	}
	if contractPathID(r) > 0 {
		d, err := c.contracts.Detail(r.Context(), a, pathID(r), r.PathValue("kind"), contractPathID(r), c.vendor)
		if err == nil {
			c.Render(w, r, pages.CampaignContractDetailPage(d, c.vendor, invalid.Fields))
			return
		}
	}
	message := invalid.Fields["_form"]
	if message == "" {
		message = "Review the agreement details before saving again."
	}
	c.Render(w, r, pages.WorkspaceErrorPage(status, message))
}

func (c *CampaignContractController) Source(w http.ResponseWriter, r *http.Request) {
	if c.vendor {
		c.failure(w, r, services.ErrForbidden)
		return
	}
	d, ok := c.load(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Detail.Name() + "-source.json"}))
	_ = json.NewEncoder(w).Encode(map[string]any{"fields": json.RawMessage(d.Detail.Data), "original_source_bytes": json.RawMessage(d.Detail.OriginalSourceBytes), "original_source_encodings": json.RawMessage(d.Detail.OriginalSourceEncodings), "bytes_snapshot_id": d.Detail.BytesSnapshotID})
}
func (c *CampaignContractController) Print(w http.ResponseWriter, r *http.Request) {
	d, ok := c.load(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = pages.ContractPrintDocument(d).Render(r.Context(), w)
}
func (c *CampaignContractController) PDF(w http.ResponseWriter, r *http.Request) {
	d, ok := c.load(w, r)
	if !ok {
		return
	}
	c.pdfResponse(w, r, d)
}
func (c *CampaignContractController) pdfResponse(w http.ResponseWriter, r *http.Request, d models.CampaignContracts) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	revision := d.Detail.Revision
	if raw := r.URL.Query().Get("revision"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n <= 0 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		revision = n
	}
	view, e := services.ContractVersion(d, revision)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	pdf, e := c.documentPDF(r.Context(), a, view)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fmt.Sprintf("%s-r%d.pdf", view.Detail.Name(), revision)}))
	_, _ = w.Write(pdf)
}
func (c *CampaignContractController) documentPDF(ctx context.Context, a models.StaffProfile, d models.CampaignContracts) ([]byte, error) {
	format := d.UnitFormat
	if format == "" {
		format = "both"
		if c.vendor {
			format = "vendor"
		}
	}
	d.UnitFormat = format
	cache := d.Detail.Value("sortNotice") == ""
	if cache {
		asset, e := c.contracts.Artifact(ctx, a, d.Campaign.ID, d.Detail.Kind, d.Detail.ID, d.Detail.Revision, format, c.vendor)
		if e == nil {
			return c.documentBytes(ctx, asset.StorageKey)
		}
		if !errors.Is(e, services.ErrNotFound) {
			return nil, e
		}
	}
	if c.pdf == nil {
		return nil, errors.New("contract PDF renderer unavailable")
	}
	var html bytes.Buffer
	if e := pages.ContractPrintDocument(d).Render(ctx, &html); e != nil {
		return nil, e
	}
	attachments := [][]byte{}
	for _, at := range d.Detail.Attachments {
		key := at.Value("document")
		if assetID := at.Int("assetId"); assetID > 0 {
			asset, e := c.contracts.Asset(ctx, a, d.Campaign.ID, assetID, c.vendor)
			if e != nil {
				return nil, e
			}
			key = asset.StorageKey
		}
		data, e := c.documentBytes(ctx, key)
		if e != nil {
			return nil, e
		}
		attachments = append(attachments, data)
	}
	pdf, e := c.pdf.Render(ctx, html.Bytes(), attachments)
	if e != nil {
		return nil, e
	}
	if !cache {
		return pdf, nil
	}
	asset, e := c.files.Put(ctx, d.Detail.Name()+".pdf", bytes.NewReader(pdf))
	if e != nil {
		return nil, e
	}
	asset, e = c.contracts.SaveArtifact(ctx, a, d.Campaign.ID, d.Detail.Kind, d.Detail.ID, d.Detail.Revision, format, asset)
	if e != nil {
		return nil, e
	}
	return c.documentBytes(ctx, asset.StorageKey)
}
func (c *CampaignContractController) documentBytes(ctx context.Context, key string) ([]byte, error) {
	f, _, e := c.files.Open(ctx, key)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (32<<20)+1))
	if e != nil {
		return nil, e
	}
	if len(b) > 32<<20 {
		return nil, errors.New("agreement attachment exceeds document size limit")
	}
	return b, nil
}

func (c *CampaignContractController) File(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("assetID"), 10, 64)
	v, e := c.contracts.Asset(r.Context(), a, pathID(r), id, false)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.serveFile(w, r, v.StorageKey, v.Name)
}
func (c *CampaignContractController) LegacyFile(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	key, e := c.contracts.LegacyAttachment(r.Context(), a, pathID(r), contractPathID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.serveFile(w, r, key, "")
}
func (c *CampaignContractController) serveFile(w http.ResponseWriter, r *http.Request, key, name string) {
	f, info, e := c.files.Open(r.Context(), key)
	if e != nil {
		if os.IsNotExist(e) {
			http.Error(w, "The original file is unavailable in this checkout.", 404)
			return
		}
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	if name == "" {
		name = info.Name
	}
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, info.Modified, f)
}

func (c *CampaignContractController) SortedPDF(w http.ResponseWriter, r *http.Request) {
	d, ok := c.load(w, r)
	if !ok {
		return
	}
	if c.vendor || c.workbook == nil {
		c.failure(w, r, services.ErrForbidden)
		return
	}
	if r.ParseMultipartForm(1<<20) != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, header, e := r.FormFile("workbook")
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if e != nil || len(data) > 16<<20 {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	book, e := c.workbook.Read(r.Context(), header.Filename, data)
	if e != nil {
		c.contractFailure(w, r, models.StaffProfile{}, models.ContractChange{}, contractValidation(e.Error()))
		return
	}
	row, _ := strconv.Atoi(r.PostForm.Get("sort_header"))
	options := contracts.SortOptions{Sheet: r.PostForm.Get("sort_sheet"), Header: row, Column: r.PostForm.Get("sort_column"), Mode: r.PostForm.Get("sort_mode")}
	lines, matched, e := contracts.SortLines(d.Detail.Lines, book, options)
	if e != nil {
		c.contractFailure(w, r, models.StaffProfile{}, models.ContractChange{}, contractValidation(e.Error()))
		return
	}
	d.Detail.Lines = lines
	d.Detail.Values["sortNotice"] = fmt.Sprintf("Custom display order: %d of %d agreement lines matched the uploaded workbook. Unmatched lines follow in their original order. Agreement facts and signatures are unchanged.", matched, len(lines))
	c.pdfResponse(w, r, d)
}

func (c *CampaignContractController) PreparationHistory(w http.ResponseWriter, r *http.Request) {
	if c.vendor || len(models.ContractFields(r.PathValue("kind"))) == 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	d, ok := c.load(w, r)
	if !ok {
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.ContractPreparationHistoryPage(d))
}
