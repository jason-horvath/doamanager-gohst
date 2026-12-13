package downloads

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"regexp"
	"sort"
	"strings"
	"time"
)

var unsafe = regexp.MustCompile(`[^a-zA-Z0-9_-]`)
var dashes = regexp.MustCompile(`-+`)
var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

func Part(s, fallback string) string {
	s = strings.TrimSpace(s)
	s = unsafe.ReplaceAllString(strings.ReplaceAll(s, " ", "-"), "")
	s = strings.Trim(dashes.ReplaceAllString(s, "-"), "-")
	if s == "" {
		s = fallback
	}
	if len(s) > 120 {
		s = s[:120]
	}
	if reserved.MatchString(s) {
		s = fallback + "-" + s
	}
	return s
}
func Unique(used map[string]bool, path string) string {
	base := path
	extension := ""
	if i := strings.LastIndex(path, "."); i > strings.LastIndex(path, "/") {
		base, extension = path[:i], path[i:]
	}
	for n := 2; used[strings.ToLower(path)]; n++ {
		path = fmt.Sprintf("%s-%d%s", base, n, extension)
	}
	used[strings.ToLower(path)] = true
	return path
}
func Identifier(id int64, number, format string) string {
	return (models.CampaignPDFBoard{ID: id, Number: number}).Identifier(format)
}
func Due(start string) (digital, static string) {
	d, e := time.Parse("2006-01-02", strings.TrimSpace(start)[:min(10, len(strings.TrimSpace(start)))])
	if e != nil {
		return "TBD", "TBD"
	}
	s := d.AddDate(0, 0, -7)
	for n := 0; n < 5; {
		d = d.AddDate(0, 0, -1)
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			n++
		}
	}
	return d.Format("Jan 2, 2006"), s.Format("Jan 2, 2006")
}
func Plan(source models.DownloadSource, o models.DownloadOptions) (models.DownloadPayload, error) {
	p := models.DownloadPayload{Source: source, Options: o, Files: map[string]models.DownloadFile{}}
	if o.Format != "both" && o.Format != "id" && o.Format != "unitNumber" {
		return p, fmt.Errorf("Choose an identifier format.")
	}
	campaign := source.PDF.Document.Campaign
	root := Part(campaign.DisplayName(), "Campaign") + fmt.Sprintf("-Proposal-%d-Assets", campaign.ID)
	used := map[string]bool{}
	if o.Kind == "photos" {
		p.Name = fmt.Sprintf("Proposal-%d-Photos.zip", campaign.ID)
		for _, b := range source.Photos {
			if !b.Assigned {
				continue
			}
			market := Part(b.Market, "Unknown-Market")
			name := fmt.Sprintf("Proposal-%d/%s/%s-%s", campaign.ID, market, market, Part(Identifier(b.BoardID, b.Number, o.Format), "unit"))
			p.Members = append(p.Members, models.DownloadMember{Name: Unique(used, name), Label: Identifier(b.BoardID, b.Number, o.Format), Kind: "photo", EntryID: b.EntryID, MarketID: b.MarketID, Key: b.Key})
		}
		if len(p.Members) == 0 {
			return p, fmt.Errorf("No photos are assigned to this selection.")
		}
		if len(p.Members) > 5000 {
			return p, fmt.Errorf("Choose a smaller scope; photo archives support up to 5,000 entries.")
		}
	} else if o.Kind == "package" || o.Kind == "pdf" {
		available := map[int64]string{}
		for _, m := range source.Markets {
			available[m.ID] = m.Name
		}

		if len(o.Selections) == 0 || len(o.Selections) > 1500 {
			return p, fmt.Errorf("Choose documents from one to 500 available markets.")
		}
		chosen := map[int64]map[string]bool{}
		for _, s := range o.Selections {
			if _, ok := available[s.MarketID]; !ok || len(s.Types) == 0 || len(s.Types) > 3 {
				return p, fmt.Errorf("A selected market or document choice is unavailable.")
			}
			if chosen[s.MarketID] == nil {
				chosen[s.MarketID] = map[string]bool{}
			}
			for _, t := range s.Types {
				if t != "specs" && t != "shipping" && t != "campaign" {
					return p, fmt.Errorf("Unknown document type.")
				}
				chosen[s.MarketID][t] = true
			}
		}
		if len(chosen) > 500 {
			return p, fmt.Errorf("Choose up to 500 markets.")
		}
		ids := []int64{}
		for id := range chosen {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		p.Options.Selections = []models.DownloadSelection{}
		for _, id := range ids {
			folder := Unique(used, Part(available[id], fmt.Sprintf("Market-%d", id)))
			types := []string{}
			for _, t := range []string{"specs", "shipping", "campaign"} {
				if !chosen[id][t] {
					continue
				}
				types = append(types, t)
				suffix := map[string]string{"specs": "Spec-Sheets", "shipping": "Spec-Sheets-with-Shipping", "campaign": "Campaign"}[t]
				p.Members = append(p.Members, models.DownloadMember{Name: root + "/" + folder + "/" + folder + "-" + suffix + ".pdf", Label: available[id] + " · " + suffix, Kind: t, MarketID: id, EntryID: o.EntryID})
			}
			p.Options.Selections = append(p.Options.Selections, models.DownloadSelection{MarketID: id, Types: types})
		}
		p.Name = root + ".zip"
		if o.Kind == "pdf" {
			if len(p.Members) != 1 {
				return p, fmt.Errorf("Choose exactly one document for a direct PDF.")
			}
			parts := strings.Split(p.Members[0].Name, "/")
			p.Name = parts[len(parts)-1]
		}
	} else {
		return p, fmt.Errorf("Choose photos, an asset package or a direct PDF.")
	}
	if o.Draft {
		containsDraft := false
		for i := range p.Members {
			if p.Members[i].Kind == "campaign" {
				containsDraft = true
				p.Members[i].Name = strings.TrimSuffix(p.Members[i].Name, ".pdf") + "-Layout-Draft.pdf"
				p.Members[i].Label += " (layout draft)"
			}
		}
		if containsDraft {
			ext := ".zip"
			if o.Kind == "pdf" {
				ext = ".pdf"
			}
			p.Name = strings.TrimSuffix(p.Name, ext) + "-Layout-Draft" + ext
		}
	}
	raw, _ := json.Marshal(struct {
		Format     string
		Selections []models.DownloadSelection
		Entry      int64
		Draft      bool
		Map        string
		Kind       string
	}{o.Format, p.Options.Selections, o.EntryID, o.Draft, o.MapStyle, o.Kind})
	sum := sha256.Sum256(raw)
	p.Fingerprint = hex.EncodeToString(sum[:])
	return p, nil
}
