package activity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"gohst/app/models"
)

func Decode(raw json.RawMessage) map[string]any {
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	_ = d.Decode(&m)
	if m == nil {
		return map[string]any{}
	}
	return m
}
func Text(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return string(t)
	case bool:
		if t {
			return "Yes"
		}
		return "No"
	}
	return ""
}
func First(values ...any) string {
	for _, v := range values {
		if t := strings.TrimSpace(Text(v)); t != "" {
			return t
		}
	}
	return ""
}
func ID(v any) int64 { n, _ := strconv.ParseInt(Text(v), 10, 64); return n }
func EntityURL(kind string, id int64) string {
	return "/activity/entities/" + url.PathEscape(kind) + "/" + strconv.FormatInt(id, 10)
}
func EventURL(id int64) string { return "/activity/" + strconv.FormatInt(id, 10) }
func AssetKey(source string) string {
	source = strings.TrimSpace(source)
	if strings.Contains(source, "\\") {
		return ""
	}
	u, err := url.Parse(source)
	if err != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if u.IsAbs() && u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	if u.Host != "" && u.Hostname() != "doamanager.com" && u.Hostname() != "www.doamanager.com" {
		return ""
	}
	key := strings.TrimPrefix(u.Path, "/")
	for _, prefix := range []string{"../DOA/", "DOA/", "./"} {
		key = strings.TrimPrefix(key, prefix)
	}
	if !strings.HasPrefix(key, "documents/") {
		return ""
	}
	for _, part := range strings.Split(key, "/") {
		if part == ".." || strings.HasPrefix(part, ".") || part == "" {
			return ""
		}
	}
	switch strings.ToLower(path.Ext(key)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".pdf", ".xlsx", ".xls", ".docx", ".csv", ".zip":
		return key
	}
	return ""
}
func imageKey(s string) string {
	key := AssetKey(s)
	switch strings.ToLower(path.Ext(key)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return key
	}
	return ""
}
func AssetKeys(e models.ActivityEvent) (images []string, document string) {
	meta := Decode(e.SourceMetadata)
	enrich := Decode(e.Enrichment)
	doc, _ := enrich["document"].(map[string]any)
	seen := map[string]bool{}
	add := func(v string) {
		key := imageKey(v)
		if key != "" && !seen[key] {
			seen[key] = true
			images = append(images, key)
		}
	}
	add(e.ThumbnailSource)
	if doc != nil {
		document = AssetKey(Text(doc["path"]))
		add(Text(doc["path"]))
	}
	for _, name := range []string{"mediaUrls", "thumbnailUrls", "imageUrls", "images"} {
		if items, ok := meta[name].([]any); ok {
			for _, v := range items {
				if obj, ok := v.(map[string]any); ok {
					add(First(obj["url"], obj["thumbnailUrl"]))
				} else {
					add(Text(v))
				}
			}
		}
	}
	return images, document
}
func Present(e *models.ActivityEvent, available map[string]bool) {
	e.Blocks = []models.ActivityBlock{}
	e.Images = []models.ActivityImage{}
	meta, enrich := Decode(e.SourceMetadata), Decode(e.Enrichment)
	presentHeading(e, meta, enrich)
	add := func(title string, fields ...models.ActivityField) {
		clean := []models.ActivityField{}
		for _, f := range fields {
			if strings.TrimSpace(f.Value) != "" {
				clean = append(clean, f)
			}
		}
		if len(clean) > 0 {
			e.Blocks = append(e.Blocks, models.ActivityBlock{Title: title, Fields: clean})
		}
	}
	field := func(label, value string) models.ActivityField {
		return models.ActivityField{Label: label, Value: value}
	}
	ref := func(label string, id *int64, kind string) models.ActivityField {
		if id == nil {
			return field(label, "")
		}
		return models.ActivityField{Label: label, Value: fmt.Sprintf("%s #%d", strings.ReplaceAll(kind, "_", " "), *id), URL: EntityURL(kind, *id)}
	}
	if e.SubjectID != nil {
		add("Subject", ref("Record", e.SubjectID, e.SubjectType))
	}
	campaign, _ := enrich["campaign"].(map[string]any)
	if campaign != nil && First(campaign["name"]) != "" {
		f := field("Campaign", Text(campaign["name"]))
		if e.CampaignID != nil {
			f.URL = "/campaigns/" + strconv.FormatInt(*e.CampaignID, 10)
		}
		add("Campaign", f, companyField("Client", Text(campaign["client"]), ID(campaign["client_id"])), companyField("Agency", Text(campaign["agency"]), ID(campaign["agency_id"])), field("Sales lead", Text(campaign["owner"])), field("CSR", Text(campaign["csr"])), field("Flight starts", Text(campaign["start"])), field("Flight ends", Text(campaign["end"])))
	} else if First(meta["proposalTitle"]) != "" {
		add("Campaign", field("Campaign", Text(meta["proposalTitle"])))
	}
	board, _ := enrich["board"].(map[string]any)
	if board != nil && Text(board["unit"]) != "" {
		f := field("Unit", Text(board["unit"]))
		bid := ID(board["id"])
		if bid > 0 {
			f.URL = "/inventory/" + strconv.FormatInt(bid, 10)
		}
		add("Board", f, field("Vendor", Text(board["vendor"])), field("Market", Text(board["market"])), field("Format", Text(board["format"])), field("Location", First(board["address"], board["name"])), field("City / state", strings.TrimSpace(Text(board["city"])+" "+Text(board["state"]))), field("Latitude", Text(board["latitude"])), field("Longitude", Text(board["longitude"])), field("Height", Text(board["height"])), field("Width", Text(board["width"])))
	}
	doc, _ := enrich["document"].(map[string]any)
	if doc != nil || First(meta["documentTitle"], meta["fileName"]) != "" {
		if doc == nil {
			doc = map[string]any{}
		}
		add("Document", field("Title", First(meta["documentTitle"], doc["title"])), field("File name", First(meta["fileName"], doc["name"])), field("Type", fileType(First(meta["documentType"], doc["mime"]))), field("Size", fileSize(First(meta["fileSize"], doc["size"]))), field("Attached", sourceDateTime(Text(doc["created"]))))
	}
	if strings.HasPrefix(e.EventType, "vendor_response_") {
		add("Vendor response", field("Status", map[bool]string{true: "Declined", false: "Submitted"}[e.EventType == "vendor_response_declined"]), field("Vendor", First(meta["vendorName"], e.ActorLabel)), field("Reason / notes", Text(meta["note"])), field("Flight starts", Text(meta["flightStartDate"])), field("Flight ends", Text(meta["flightEndDate"])))
	}
	if e.EventType == "vendor_hold_response_submitted" {
		add("Hold response", field("Vendor", Text(meta["vendorName"])), field("Responses", Text(meta["responseCount"])), field("Accepted", Text(meta["acceptedCount"])), field("Declined", Text(meta["declinedCount"])), field("Backup", Text(meta["backupCount"])))
	}
	order, _ := enrich["order"].(map[string]any)
	if order != nil || strings.HasPrefix(e.EventType, "insertion_order_") {
		if order == nil {
			order = map[string]any{}
		}
		add("Insertion order", field("Vendor", First(meta["vendorName"], order["vendor"])), field("Contract", First(meta["contractNumber"], order["number"])), field("Version", First(meta["versionNumber"], order["version"])), field("Total cost (as recorded)", First(meta["totalCost"], order["total"])), field("Signer", Text(meta["signerName"])), field("Signer type", Text(meta["signerType"])), field("Contract date", Text(order["date"])))
	}
	pop, _ := enrich["pop"].(map[string]any)
	if pop != nil {
		status := "Pending review"
		if ID(pop["reviewer_id"]) > 0 || Text(pop["processed"]) != "" && !strings.HasPrefix(Text(pop["processed"]), "0000-") {
			status = "Approved"
			if ID(pop["row_status"]) == 0 {
				status = "Rejected"
			}
		}
		add("Proof of performance", field("Status", status), field("Reviewer", Text(pop["reviewer"])), field("Processed", Text(pop["processed"])))
	}
	task, _ := enrich["task"].(map[string]any)
	if task != nil || strings.HasPrefix(e.EventType, "proposal_activity_") {
		if task == nil {
			task = map[string]any{}
		}
		add("Campaign activity", field("Type", Text(meta["activityType"])), field("Description", Text(task["description"])), field("Due", First(meta["dueDate"], task["due"])), field("Completed", First(meta["completedDate"], task["completed"])))
	}
	if e.SubjectType == "company" {
		add("Company", field("Name", Text(meta["companyName"])), field("Type", First(meta["companyTypeLabel"], meta["companyType"])), field("Status", Text(meta["status"])), field("Address", First(meta["address"], meta["address1"])), field("City", Text(meta["city"])), field("State", Text(meta["state"])), field("Phone", Text(meta["phone"])), field("Email", Text(meta["email"])))
	}
	if strings.HasPrefix(e.EventType, "play_logs_") {
		add("Playback", field("Action", e.EventLabel), field("Partner campaign", First(meta["partnerCampaignId"], meta["externalCampaignId"])), field("Status", Text(meta["status"])))
	}
	if e.EventType == "activity_shared" && ID(meta["originalEventId"]) > 0 {
		add("Shared activity", models.ActivityField{Label: "Original event", Value: First(meta["originalTitle"], "View original activity"), URL: EventURL(ID(meta["originalEventId"]))})
	}
	images, document := AssetKeys(*e)
	for index, key := range images {
		if index >= 4 {
			break
		}
		if available[key] {
			e.Images = append(e.Images, models.ActivityImage{URL: fmt.Sprintf("/activity/media/%d/%d", e.ID, index), Alt: First(meta["documentTitle"], meta["unitNumber"], e.Title)})
		}
	}
	if document != "" && available[document] {
		e.DocumentURL = fmt.Sprintf("/activity/%d/document", e.ID)
		if strings.EqualFold(path.Ext(document), ".pdf") {
			e.PDFPreviewURL = e.DocumentURL + "?preview=1"
		}
	}
	e.OpenURL = EventURL(e.ID)
	if e.SubjectID != nil && *e.SubjectID > 0 {
		switch e.SubjectType {
		case "proposal":
			e.OpenURL = "/campaigns/" + strconv.FormatInt(*e.SubjectID, 10)
		case "insertion_order":
			if e.CampaignID != nil && *e.CampaignID > 0 {
				e.OpenURL = fmt.Sprintf("/campaigns/%d/contracts/vendor/%d", *e.CampaignID, *e.SubjectID)
			}
		case "agency_contract":
			if e.CampaignID != nil && *e.CampaignID > 0 {
				e.OpenURL = fmt.Sprintf("/campaigns/%d/contracts/agency/%d", *e.CampaignID, *e.SubjectID)
			}
		case "billboard":
			e.OpenURL = "/inventory/" + strconv.FormatInt(*e.SubjectID, 10)
		case "company":
			e.OpenURL = "/companies/" + strconv.FormatInt(*e.SubjectID, 10)
		case "contact":
			e.OpenURL = "/contacts/" + strconv.FormatInt(*e.SubjectID, 10)
		case "document":
			if e.CampaignID != nil && *e.CampaignID > 0 && (strings.HasPrefix(e.EventType, "campaign_document_") || e.EventType == "proposal_document_attached" || e.EventType == "vendor_document_uploaded") {
				e.OpenURL = fmt.Sprintf("/campaigns/%d/documents/%d", *e.CampaignID, *e.SubjectID)
			} else if e.PDFPreviewURL != "" {
				e.OpenURL = e.PDFPreviewURL
			} else if e.DocumentURL != "" {
				e.OpenURL = e.DocumentURL
			} else if e.CampaignID != nil && *e.CampaignID > 0 {
				e.OpenURL = "/campaigns/" + strconv.FormatInt(*e.CampaignID, 10)
			}
		}
	}

	if _, ok := meta["mediaAction"]; ok && e.CampaignID != nil {
		e.OpenURL = fmt.Sprintf("/campaigns/%d/media", *e.CampaignID)
		if action, ok := meta["mediaAction"].(string); ok && (action == "exclude" || action == "unexclude") {
			e.OpenURL += "?state=excluded"
		}
	}
	if id := ID(meta["pdfJobId"]); id > 0 && e.CampaignID != nil {
		e.OpenURL = fmt.Sprintf("/campaigns/%d/pdfs/%d", *e.CampaignID, id)
	}
	if id := ID(meta["vendorNoteId"]); id > 0 && e.CampaignID != nil {
		e.OpenURL = fmt.Sprintf("/campaigns/%d/vendor-notes/%d", *e.CampaignID, id)
	}

	if company := ID(meta["rfpCompanyId"]); company > 0 && e.CampaignID != nil && *e.CampaignID > 0 && (strings.HasPrefix(e.EventType, "vendor_response_") || strings.HasPrefix(e.EventType, "rfp_request_")) {
		e.OpenURL = fmt.Sprintf("/campaigns/%d/rfp/vendors/%d/response", *e.CampaignID, company)
	}

}

func companyField(label, value string, id int64) models.ActivityField {
	f := models.ActivityField{Label: label, Value: value}
	if id > 0 {
		f.URL = "/companies/" + strconv.FormatInt(id, 10)
	}
	return f
}
func fileSize(value string) string {
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || n < 0 {
		return value
	}
	if n >= 1048576 {
		return fmt.Sprintf("%.1f MB", n/1048576)
	}
	if n >= 1024 {
		return fmt.Sprintf("%.1f KB", n/1024)
	}
	return fmt.Sprintf("%.0f bytes", n)
}
func presentHeading(e *models.ActivityEvent, meta, enrich map[string]any) {
	e.PrimaryText = First(meta["proposalTitle"], e.Title)
	e.SecondaryText = e.Summary
	e.Indicators = []models.ActivityField{}
	e.MapPoints = []models.ActivityMapPoint{}
	campaign, _ := enrich["campaign"].(map[string]any)
	board, _ := enrich["board"].(map[string]any)
	switch {
	case e.EventType == "activity_shared":
		e.PrimaryText = First(meta["originalTitle"], e.Title)
	case strings.HasPrefix(e.EventType, "company_"):
		e.PrimaryText = First(meta["companyName"], e.Summary, e.Title)
	case strings.Contains(e.EventType, "image") || e.EventType == "pop_uploaded" || e.EventType == "pop_processed" || e.EventType == "proposal_pop_uploaded":
		if unit := First(meta["unitNumber"], board["unit"]); unit != "" {
			e.PrimaryText = "Unit " + unit
		}
	case strings.Contains(e.EventType, "document") || e.EventType == "vendor_custom_spec_sheet_uploaded":
		e.PrimaryText = First(meta["documentTitle"], meta["fileName"], e.Title)
	case strings.HasPrefix(e.EventType, "vendor_response_") || strings.HasPrefix(e.EventType, "insertion_order_") || e.EventType == "vendor_hold_response_submitted":
		e.PrimaryText = First(meta["vendorName"], e.Title)
	case strings.HasPrefix(e.EventType, "proposal_") || strings.HasPrefix(e.EventType, "campaign_") || strings.HasPrefix(e.EventType, "play_logs_"):
		e.PrimaryText = First(meta["proposalTitle"], campaign["name"], e.Title)
	}
	if changes, ok := meta["changes"].([]any); ok {
		for i, item := range changes {
			if i >= 5 {
				break
			}
			if c, ok := item.(map[string]any); ok && Text(c["label"]) != "" {
				e.Indicators = append(e.Indicators, models.ActivityField{Label: Text(c["label"]), Value: First(c["old"], "blank") + " → " + First(c["new"], "blank")})
			}
		}
	}
	addPoint := func(lat, lon, label string) {
		a, ea := strconv.ParseFloat(lat, 64)
		b, eb := strconv.ParseFloat(lon, 64)
		if ea == nil && eb == nil && !math.IsNaN(a) && !math.IsNaN(b) && !math.IsInf(a, 0) && !math.IsInf(b, 0) && a >= -85.0511 && a <= 85.0511 && b >= -180 && b <= 180 && (a != 0 || b != 0) {
			e.MapPoints = append(e.MapPoints, models.ActivityMapPoint{Latitude: a, Longitude: b, Label: label})
		}
	}
	addPoint(Text(board["latitude"]), Text(board["longitude"]), First(board["unit"], e.PrimaryText))
}

func sourceDateTime(raw string) string {
	for _, layout := range []string{"2006-01-02 15:04:05.999999", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.Format("1/2/2006 3:04 PM")
		}
	}
	return raw
}
func fileType(raw string) string {
	switch raw {
	case "application/pdf":
		return "PDF"
	case "image/jpeg":
		return "JPG"
	case "image/png":
		return "PNG"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "Excel workbook"
	}
	return raw
}
