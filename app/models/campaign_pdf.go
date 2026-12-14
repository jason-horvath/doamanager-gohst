package models

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type CampaignPDFOptions struct {
	EntryID     int64  `json:"entry_id,omitempty"`
	UseDefaults bool   `json:"-"`
	MarketID    int64  `json:"market_id"`
	Format      string `json:"format"`
	Cover       bool   `json:"cover"`
	Key         bool   `json:"key"`
	MapOnly     bool   `json:"map_only"`
	Draft       bool   `json:"draft"`
	MapStyle    string `json:"map_style"`
	RequestKey  string `json:"request_key"`
}
type CampaignPDFImage struct {
	Key     string `json:"key"`
	Data    string `json:"-"`
	Digest  string `json:"digest,omitempty"`
	Missing bool   `json:"-"`
}
type CampaignPDFBoard struct {
	EntryID         int64            `json:"entry_id"`
	ID              int64            `json:"id"`
	MarketID        int64            `json:"market_id"`
	Market          string           `json:"market"`
	Number          string           `json:"number"`
	Name            string           `json:"name"`
	Address         string           `json:"address"`
	Vendor          string           `json:"vendor"`
	Format          string           `json:"format"`
	Facing          string           `json:"facing"`
	Description     string           `json:"description"`
	Height          string           `json:"height"`
	Width           string           `json:"width"`
	AdHeight        string           `json:"ad_height"`
	AdWidth         string           `json:"ad_width"`
	Impressions     string           `json:"impressions"`
	DEC             string           `json:"dec"`
	Spot            string           `json:"spot"`
	Loop            string           `json:"loop"`
	Digital         bool             `json:"digital"`
	Selected        bool             `json:"selected"`
	MapOnly         bool             `json:"map_only"`
	Archived        bool             `json:"archived"`
	Found           bool             `json:"found"`
	ShowMap         bool             `json:"show_map"`
	LocationImage   bool             `json:"location_image"`
	DetailImage     bool             `json:"detail_image"`
	Latitude        *float64         `json:"latitude"`
	Longitude       *float64         `json:"longitude"`
	MarketLatitude  *float64         `json:"market_latitude"`
	MarketLongitude *float64         `json:"market_longitude"`
	Pin             string           `json:"pin"`
	Logo            CampaignPDFImage `json:"-"`
	Photo           CampaignPDFImage `json:"-"`
	Location        CampaignPDFImage `json:"-"`
	Detail          CampaignPDFImage `json:"-"`
	Closest         string           `json:"closest"`
	InRange         int              `json:"in_range"`
}

func (b CampaignPDFBoard) Identifier(format string) string {
	b.Number = strings.TrimSpace(b.Number)
	switch format {
	case "id":
		return fmt.Sprint(b.ID)
	case "unitNumber":
		return b.Number
	default:
		if b.Number == "" {
			return fmt.Sprint(b.ID)
		}
		return fmt.Sprintf("%d (%s)", b.ID, b.Number)
	}
}

type CampaignPDFTarget struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Address   string   `json:"address"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	MarketID  int64    `json:"market_id"`
	Pin       string   `json:"pin"`
}
type CampaignPDFMarket struct {
	ID      int64               `json:"id"`
	Name    string              `json:"name"`
	Boards  []CampaignPDFBoard  `json:"boards"`
	Targets []CampaignPDFTarget `json:"targets"`
}
type CampaignPDFSnapshot struct {
	SourceIncomplete bool                `json:"source_incomplete"`
	BaseSnapshotID   int64               `json:"base_snapshot_id"`
	DirectionDigest  string              `json:"direction_digest"`
	DefaultFormat    string              `json:"default_format"`
	FormatRevision   int64               `json:"format_revision"`
	Campaign         Campaign            `json:"campaign"`
	Options          CampaignPDFOptions  `json:"options"`
	Buyer            string              `json:"buyer"`
	ContactEmail     string              `json:"contact_email"`
	ContactPhone     string              `json:"contact_phone"`
	VendorNames      bool                `json:"vendor_names"`
	MaxProximity     float64             `json:"max_proximity"`
	Radius           float64             `json:"radius"`
	CapturedAt       time.Time           `json:"captured_at"`
	BaseCapturedAt   *time.Time          `json:"base_captured_at"`
	Markets          []CampaignPDFMarket `json:"markets"`
	Warnings         []string            `json:"warnings"`
	Selected         int                 `json:"selected"`
	MapBoards        int                 `json:"map_boards"`
}
type CampaignPDFPayload struct {
	RetryOf  int64                       `json:"retry_of,omitempty"`
	Document CampaignPDFSnapshot         `json:"document"`
	Images   map[string]CampaignPDFImage `json:"images"`
}

func (p *CampaignPDFPayload) CollectImages() {
	p.Images = map[string]CampaignPDFImage{}
	for _, m := range p.Document.Markets {
		for _, b := range m.Boards {
			for key, img := range map[string]CampaignPDFImage{"photo": b.Photo, "location": b.Location, "detail": b.Detail, "logo": b.Logo} {
				p.Images[fmt.Sprintf("%d:%s", b.EntryID, key)] = img
			}
		}
	}
}
func (p *CampaignPDFPayload) RestoreImages() {
	for mi := range p.Document.Markets {
		for bi := range p.Document.Markets[mi].Boards {
			b := &p.Document.Markets[mi].Boards[bi]
			b.Logo = p.Images[fmt.Sprintf("%d:logo", b.EntryID)]
			b.Photo = p.Images[fmt.Sprintf("%d:photo", b.EntryID)]
			b.Location = p.Images[fmt.Sprintf("%d:location", b.EntryID)]
			b.Detail = p.Images[fmt.Sprintf("%d:detail", b.EntryID)]
		}
	}
}

type CampaignPDFJob struct {
	RetryOf     int64               `json:"retry_of,omitempty"`
	ID          int64               `json:"id"`
	CampaignID  int64               `json:"campaign_id"`
	ActorID     int64               `json:"actor_id"`
	AuthVersion int64               `json:"-"`
	Actor       string              `json:"actor"`
	State       string              `json:"state"`
	Progress    int                 `json:"progress"`
	Attempts    int                 `json:"attempts"`
	Error       string              `json:"error"`
	CreatedAt   time.Time           `json:"created_at"`
	FinishedAt  *time.Time          `json:"finished_at"`
	Name        string              `json:"name"`
	Size        int64               `json:"size"`
	Digest      string              `json:"digest"`
	StorageKey  string              `json:"-"`
	Payload     json.RawMessage     `json:"-"`
	LeaseToken  string              `json:"-"`
	Manifest    json.RawMessage     `json:"manifest"`
	Document    CampaignPDFSnapshot `json:"document"`
}
type CampaignPDFPage struct {
	Snapshot CampaignPDFSnapshot `json:"snapshot"`
	Jobs     []CampaignPDFJob    `json:"jobs"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	Job      *CampaignPDFJob     `json:"job,omitempty"`
	MapReady bool                `json:"street_maps_ready"`
}
