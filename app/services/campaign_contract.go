package services

import (
	"context"
	"gohst/app/contracts"
	"gohst/app/models"
	"gohst/app/richtext"
	"io"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type ContractRepository interface {
	List(context.Context, models.StaffProfile, int64, int64, string, string, int, bool) (models.CampaignContracts, error)
	Detail(context.Context, models.StaffProfile, int64, string, int64, bool) (models.CampaignContracts, error)
	Preview(context.Context, int64, int64, string) (models.ContractRecord, error)
	Change(context.Context, models.StaffProfile, int64, string, int64, string, models.ContractChange) (models.ContractRecord, error)
	AddAsset(context.Context, int64, int64, models.FlightAsset) (models.FlightAsset, error)
	Asset(context.Context, models.StaffProfile, int64, int64, bool) (models.FlightAsset, error)
}

// Files/PDF are consumer-owned ports; business policy never imports a provider.
type ContractAttachmentRepository interface {
	Attachment(context.Context, int64, int64) (string, error)
}
type ContractFiles interface {
	Put(context.Context, string, io.Reader) (models.FlightAsset, error)
	Open(context.Context, string) (ActivityAsset, ActivityAssetInfo, error)
}
type ContractWorkbook interface {
	Read(context.Context, string, []byte) (contracts.Workbook, error)
}
type ContractPDF interface {
	Render(context.Context, []byte, [][]byte) ([]byte, error)
}
type ContractService struct {
	repository ContractRepository
	files      ContractFiles
}

func NewContractService(r ContractRepository) *ContractService {
	return &ContractService{repository: r}
}
func (s *ContractService) List(ctx context.Context, a models.StaffProfile, campaign, party int64, state, q string, page int, vendor bool) (models.CampaignContracts, error) {
	if (!vendor && !canBrowse(a)) || (vendor && a.Role != "vendor") {
		return models.CampaignContracts{}, ErrForbidden
	}
	if vendor && party <= 0 {
		return models.CampaignContracts{}, ErrNotFound
	}
	if !vendor && campaign <= 0 {
		return models.CampaignContracts{}, ErrNotFound
	}
	if state == "" {
		state = "current"
	}
	if state != "current" && state != "history" && state != "all" && state != "deleted" {
		return models.CampaignContracts{}, ErrInvalidFilter
	}
	var e error
	q, page, _, e = normalizeCampaignPage(q, page, 25)
	if e != nil {
		return models.CampaignContracts{}, e
	}
	d, e := s.repository.List(ctx, a, campaign, party, state, q, page, vendor)
	if vendor {
		scrubVendorContracts(&d)
	}
	return d, notFound(e)
}
func (s *ContractService) Detail(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id int64, vendor bool) (models.CampaignContracts, error) {
	if (!vendor && !canBrowse(a)) || (vendor && a.Role != "vendor") {
		return models.CampaignContracts{}, ErrForbidden
	}
	if (kind != "vendor" && kind != "agency" && len(models.ContractFields(kind)) == 0) || id <= 0 || (!vendor && campaign <= 0) {
		return models.CampaignContracts{}, ErrNotFound
	}
	d, e := s.repository.Detail(ctx, a, campaign, kind, id, vendor)
	if vendor {
		scrubVendorContracts(&d)
	}
	return d, notFound(e)
}
func (s *ContractService) Preview(ctx context.Context, a models.StaffProfile, campaign, party int64, kind string) (models.ContractRecord, error) {
	if !canBrowse(a) {
		return models.ContractRecord{}, ErrForbidden
	}
	if campaign <= 0 || party <= 0 || (kind != "vendor" && kind != "agency") {
		return models.ContractRecord{}, ErrNotFound
	}
	d, e := s.repository.Preview(ctx, campaign, party, kind)
	if e == nil {
		d.Warnings = append(d.Warnings, s.missingContractFiles(ctx, a, d)...)
	}
	return d, notFound(e)
}
func (s *ContractService) Change(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id int64, action string, c models.ContractChange) (models.ContractRecord, error) {
	if action == "vendor-sign" {
		if a.Role != "vendor" || kind != "vendor" {
			return models.ContractRecord{}, ErrForbidden
		}
	} else if !canBrowse(a) {
		return models.ContractRecord{}, ErrForbidden
	}
	if campaign <= 0 || c.PartyID < 0 || id < 0 {
		return models.ContractRecord{}, ErrNotFound
	}
	allowed := map[string]bool{"create": true, "update": true, "delete": true, "restore": true, "select": true, "draft": true, "issue": true, "cancel": true, "withdraw": true, "vendor-sign": true, "external-sign": true}
	if !allowed[action] {
		return models.ContractRecord{}, ErrInvalidFilter
	}
	if c.RequestKey != "" && !noteRequestKey.MatchString(c.RequestKey) {
		return models.ContractRecord{}, ErrInvalidFilter
	}
	if action == "create" || action == "draft" {
		if !noteRequestKey.MatchString(c.RequestKey) {
			return models.ContractRecord{}, ErrInvalidFilter
		}
	} else if c.Revision <= 0 && action != "select" {
		return models.ContractRecord{}, ErrInvalidFilter
	}
	problems := map[string]string{}
	if action == "create" || action == "update" {
		defs := models.ContractFields(kind)
		if len(defs) == 0 {
			return models.ContractRecord{}, ErrInvalidFilter
		}
		clean := map[string]string{}
		for _, f := range defs {
			v := strings.TrimSpace(c.Fields[f.Key])
			if !utf8.ValidString(v) || strings.ContainsRune(v, '\x00') {
				problems[f.Key] = "Enter valid text."
			}
			if f.Max > 0 && utf8.RuneCountInString(v) > f.Max {
				problems[f.Key] = "This value is too long."
			}
			if f.Type == "decimal" {
				if _, e := contracts.Decimal(v); e != nil {
					problems[f.Key] = "Enter an exact decimal amount."
				}
			}
			if f.Type == "date" {
				if _, e := time.Parse("2006-01-02", v); e != nil {
					problems[f.Key] = "Enter a valid date."
				}
			}
			if f.Type == "email" && v != "" {
				if addr, e := mail.ParseAddress(v); e != nil || addr.Address != v {
					problems[f.Key] = "Enter one email address."
				}
			}
			if f.Type == "select" && len(f.Options) > 0 {
				found := false
				for _, opt := range f.Options {
					if opt.Value == v {
						found = true
					}
				}
				if !found {
					problems[f.Key] = "Choose one of the available options."
				}
			}
			clean[f.Key] = v
		}
		for k := range c.Fields {
			found := false
			for _, f := range defs {
				if f.Key == k {
					found = true
				}
			}
			if !found {
				problems[k] = "Unsupported field."
			}
		}
		c.Fields = clean
		for _, k := range map[string][]string{"profile": {"label"}, "line": {"description"}, "note": {"title", "note"}, "attachment": {"docName"}, "review": {"reference", "reason"}, "clearance": {"reason"}}[kind] {
			if clean[k] == "" {
				problems[k] = "This field is required."
			}
		}
		if kind == "attachment" && action == "create" && clean["assetId"] == "" {
			problems["assetId"] = "Upload a supporting document."
		}
		if kind == "line" {
			if clean["endDate"] < clean["startDate"] {
				problems["endDate"] = "End date must follow the start date."
			}
			for _, k := range []string{"quantity", "periods"} {
				if n, e := contracts.Decimal(clean[k]); e == nil && n.Sign() <= 0 {
					problems[k] = "Enter a value greater than zero."
				}
			}
		}
		if kind == "note" {
			c.Fields["note"] = richtext.CleanHTML(clean["note"])
		}
	}
	if action == "issue" || action == "vendor-sign" {
		c.Initials = strings.TrimSpace(c.Initials)
		if !c.Consent {
			problems["consent"] = "Explicit agreement consent is required."
		}
		validInitials := utf8.ValidString(c.Initials)
		for _, r := range c.Initials {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' {
				validInitials = false
			}
		}
		if utf8.RuneCountInString(c.Initials) < 1 || utf8.RuneCountInString(c.Initials) > 6 || !validInitials {
			problems["initials"] = "Enter 1–6 initials."
		}
		if action == "vendor-sign" && !c.TermsConsent {
			problems["terms_consent"] = "Accept the terms separately."
		}
	}
	if action == "cancel" || action == "withdraw" || action == "external-sign" {
		c.Reason = strings.TrimSpace(c.Reason)
		if c.Reason == "" || len(c.Reason) > 4000 {
			problems["reason"] = "Provide a reason or external signing evidence."
		}
	}
	if len(problems) > 0 {
		return models.ContractRecord{}, &ValidationError{Fields: problems}
	}
	if s.files != nil && (action == "draft" || action == "issue") {
		var prepared models.ContractRecord
		var err error
		if action == "draft" {
			prepared, err = s.Preview(ctx, a, campaign, c.PartyID, kind)
		} else {
			detail, e := s.repository.Detail(ctx, a, campaign, kind, id, false)
			err = e
			prepared = detail.Detail
			prepared.Warnings = s.missingContractFiles(ctx, a, prepared)
		}
		if err != nil {
			return models.ContractRecord{}, notFound(err)
		}
		if len(prepared.Warnings) > 0 {
			return models.ContractRecord{}, &ValidationError{Fields: map[string]string{"_form": strings.Join(prepared.Warnings, " ")}}
		}
	}
	if action == "issue" {
		if s.files == nil {
			return models.ContractRecord{}, &ValidationError{Fields: map[string]string{"_form": "Document storage must be configured before an agreement can be issued."}}
		}
		var complete bool
		if artifacts, ok := s.repository.(ContractArtifactRepository); ok {
			asset, err := artifacts.Artifact(ctx, a, campaign, kind, id, c.Revision, "both", false)
			if err == nil {
				f, _, err := s.files.Open(ctx, asset.StorageKey)
				if err == nil {
					f.Close()
					complete = true
				}
			}
		}
		if !complete {
			return models.ContractRecord{}, &ValidationError{Fields: map[string]string{"_form": "Generate and review the complete draft PDF before issuing. Its supporting files must be available."}}
		}
	}

	d, e := s.repository.Change(ctx, a, campaign, kind, id, action, c)
	if a.Role == "vendor" {
		holder := models.CampaignContracts{Detail: d}
		scrubVendorContracts(&holder)
		d = holder.Detail
	}
	return d, notFound(e)
}
func (s *ContractService) AddAsset(ctx context.Context, a models.StaffProfile, campaign int64, v models.FlightAsset) (models.FlightAsset, error) {
	if !canBrowse(a) {
		return v, ErrForbidden
	}
	return s.repository.AddAsset(ctx, campaign, a.ID, v)
}
func (s *ContractService) Asset(ctx context.Context, a models.StaffProfile, campaign, id int64, vendor bool) (models.FlightAsset, error) {
	if (!vendor && !canBrowse(a)) || (vendor && a.Role != "vendor") {
		return models.FlightAsset{}, ErrForbidden
	}
	v, e := s.repository.Asset(ctx, a, campaign, id, vendor)
	return v, notFound(e)
}

func (s *ContractService) LegacyAttachment(ctx context.Context, a models.StaffProfile, campaign, id int64) (string, error) {
	if !canBrowse(a) {
		return "", ErrForbidden
	}
	r, ok := s.repository.(ContractAttachmentRepository)
	if !ok {
		return "", ErrNotFound
	}
	v, e := r.Attachment(ctx, campaign, id)
	return v, notFound(e)
}

func scrubVendorContracts(d *models.CampaignContracts) {
	d.Campaign = models.Campaign{ID: d.Campaign.ID, Name: d.Campaign.Name}
	sanitize := func(r *models.ContractRecord) {
		allowed := map[string]bool{}
		for _, k := range []string{"isCancelation", "cancellationOf", "cancellationReason", "originalTotalCost", "contractEmail", "popEmail", "csrName", "issuerAttention", "specialNotes", "specialInstructions", "contractNumber", "versionNumber", "contractDate", "campaignName", "vendorName", "vendorAddress1", "vendorAddress2", "vendorCity", "vendorState", "vendorZip", "ourCompanyName", "ourCompanyAddress", "ourCompanyCity", "ourCompanyState", "ourCompanyZip", "ourCompanyPhone", "clientName", "agencyName", "clientTerms", "agencyTerms", "termsAndConditions", "hardTakeDownDate", "addendum", "totalCost", "status", "isCancelation", "miFirst", "miLast", "miInitials", "miInitialsTS", "vendorContactFirst", "vendorContactLast", "vendorInitials", "vendorInitials2", "vendorInitialsTS", "vendorInitials2TS"} {
			allowed[k] = true
		}
		for k := range r.Values {
			if !allowed[k] {
				delete(r.Values, k)
			}
		}
		for _, line := range r.Lines {
			delete(line, "clientPeriodCost")
			delete(line, "periodCost")
			delete(line, "reviewReason")
			delete(line, "reviewId")
		}
		r.Data = nil
	}
	sanitize(&d.Detail)
	for i := range d.Records {
		sanitize(&d.Records[i])
	}
}

func (s *ContractService) WithFiles(files ContractFiles) *ContractService { s.files = files; return s }
func (s *ContractService) missingContractFiles(ctx context.Context, a models.StaffProfile, d models.ContractRecord) []string {
	if s.files == nil {
		return nil
	}
	missing := []string{}
	for _, at := range d.Attachments {
		key := at.Value("document")
		if id := at.Int("assetId"); id > 0 {
			asset, e := s.repository.Asset(ctx, a, d.CampaignID, id, false)
			if e != nil {
				missing = append(missing, "Supporting document "+at.Name()+" needs a valid file before issuance.")
				continue
			}
			key = asset.StorageKey
		}
		file, info, e := s.files.Open(ctx, key)
		if e != nil {
			missing = append(missing, "Supporting document "+at.Name()+" is unavailable. Upload a replacement before issuing a new agreement.")
		} else {
			file.Close()
			if !oneOf(info.MIME, "application/pdf", "image/png", "image/jpeg", "image/gif", "image/webp", "image/tiff") {
				missing = append(missing, "Supporting document "+at.Name()+" must be supplied as a PDF or image before issuing an agreement.")
			}
			if info.Size > 16<<20 {
				missing = append(missing, "Supporting document "+at.Name()+" exceeds the 16 MB agreement attachment limit.")
			}
		}
	}
	return missing
}
