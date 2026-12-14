package models

import (
	"encoding/json"
	"time"
)

type DownloadSelection struct {
	MarketID int64    `json:"market_id"`
	Types    []string `json:"types"`
}
type DownloadOptions struct {
	Kind       string              `json:"kind"`
	Format     string              `json:"format"`
	Selections []DownloadSelection `json:"selections"`
	EntryID    int64               `json:"entry_id,omitempty"`
	Draft      bool                `json:"draft"`
	MapStyle   string              `json:"map_style"`
	RequestKey string              `json:"request_key"`
}
type DownloadSpec struct {
	EntryID     int64  `json:"entry_id"`
	BoardID     int64  `json:"board_id"`
	MarketID    int64  `json:"market_id"`
	Market      string `json:"market"`
	Number      string `json:"number"`
	Vendor      string `json:"vendor"`
	Type        string `json:"type"`
	Digital     bool   `json:"digital"`
	Height      string `json:"height"`
	Width       string `json:"width"`
	BleedHeight string `json:"bleed_height"`
	BleedWidth  string `json:"bleed_width"`
	PixelHeight string `json:"pixel_height"`
	PixelWidth  string `json:"pixel_width"`
	ShippingID  int64  `json:"shipping_id"`
	Shipping    string `json:"shipping"`
	CustomID    int64  `json:"custom_id"`
	CustomKey   string `json:"custom_key,omitempty"`
}
type DownloadPhoto struct {
	EntryID  int64  `json:"entry_id"`
	BoardID  int64  `json:"board_id"`
	MarketID int64  `json:"market_id"`
	Market   string `json:"market"`
	Number   string `json:"number"`
	Key      string `json:"key"`
	Assigned bool   `json:"assigned"`
}
type DownloadSource struct {
	ProductionPhone string             `json:"production_phone,omitempty"`
	Markets         []DownloadMarket   `json:"markets"`
	PDF             CampaignPDFPayload `json:"pdf"`
	Specs           []DownloadSpec     `json:"specs"`
	Photos          []DownloadPhoto    `json:"photos"`
	FlightStart     string             `json:"flight_start"`
	DigitalDue      string             `json:"digital_due"`
	StaticDue       string             `json:"static_due"`
	Warnings        []string           `json:"warnings"`
}
type DownloadMember struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	MarketID int64  `json:"market_id"`
	EntryID  int64  `json:"entry_id,omitempty"`
	Key      string `json:"key,omitempty"`
	Digest   string `json:"digest,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Missing  bool   `json:"missing,omitempty"`
}
type DownloadPayload struct {
	Source      DownloadSource          `json:"source"`
	Options     DownloadOptions         `json:"options"`
	Members     []DownloadMember        `json:"members"`
	Files       map[string]DownloadFile `json:"files"`
	Name        string                  `json:"name"`
	Fingerprint string                  `json:"fingerprint"`
	RetryOf     int64                   `json:"retry_of,omitempty"`
}
type DownloadFile struct {
	Key     string `json:"key"`
	Digest  string `json:"digest"`
	MIME    string `json:"mime"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Missing bool   `json:"missing"`
}
type DownloadJob struct {
	ID          int64           `json:"id"`
	CampaignID  int64           `json:"campaign_id"`
	Campaign    string          `json:"campaign"`
	ActorID     int64           `json:"-"`
	AuthVersion int64           `json:"-"`
	Kind        string          `json:"kind"`
	State       string          `json:"state"`
	Name        string          `json:"name"`
	Progress    int             `json:"progress"`
	Current     string          `json:"current"`
	Total       int             `json:"total"`
	Completed   int             `json:"completed"`
	Error       string          `json:"error"`
	Warnings    []string        `json:"warnings"`
	Asset       FlightAsset     `json:"asset"`
	Key         string          `json:"-"`
	Payload     json.RawMessage `json:"-"`
	Manifest    json.RawMessage `json:"manifest"`
	Lease       string          `json:"-"`
	Attempts    int             `json:"-"`
	CreatedAt   time.Time       `json:"created_at"`
	ExpiresAt   time.Time       `json:"expires_at"`
	Expired     bool            `json:"expired"`
	RetryOf     int64           `json:"retry_of"`
}
type DownloadCheckpoint struct {
	Ordinal int          `json:"ordinal"`
	File    DownloadFile `json:"file"`
}
type DownloadMarket struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Boards int    `json:"boards"`
}
type DownloadPage struct {
	Input         *DownloadOptions `json:"-"`
	Campaign      *Campaign        `json:"campaign,omitempty"`
	Markets       []DownloadMarket `json:"markets"`
	Format        string           `json:"format"`
	PhotoCount    int              `json:"photo_count"`
	OmittedPhotos int              `json:"omitted_photos"`
	Warnings      []string         `json:"warnings"`
	Jobs          []DownloadJob    `json:"jobs"`
	Job           *DownloadJob     `json:"job,omitempty"`
	Page          int              `json:"page"`
	Total         int64            `json:"total"`
	RequestKey    string           `json:"request_key"`
	MapReady      bool             `json:"map_ready"`
	EntryID       int64            `json:"entry_id,omitempty"`
}
