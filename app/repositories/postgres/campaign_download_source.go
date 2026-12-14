package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/activity"
	"gohst/app/downloads"
	"gohst/app/models"
	"sort"
	"strconv"
	"strings"
	"time"
)

type CampaignDownloads struct{ db *sql.DB }

func NewCampaignDownloads(db *sql.DB) *CampaignDownloads { return &CampaignDownloads{db} }
func (r *CampaignDownloads) Source(ctx context.Context, a models.StaffProfile, c, entry int64) (models.DownloadSource, error) {
	s := models.DownloadSource{Markets: []models.DownloadMarket{}}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_download_source.go.Source")
	if e != nil {
		return s, e
	}
	defer tx.Rollback()
	s.PDF.Document, e = campaignPDFSnapshot(ctx, tx, a, c, models.CampaignPDFOptions{EntryID: entry})
	if e != nil {
		return s, e
	}

	rows, e := tx.QueryContext(ctx, `SELECT m.id,b.source_id,b.data,coalesce(loc.data,'{}'),coalesce(st.code,''),mk.source_id IS NOT NULL,coalesce(mk.data->>'dmaShort',''),coalesce(nullif(mk.data->>'dmaShort',''),mk.data->>'dma','Unassigned market'),coalesce((SELECT f.storage_key FROM documents.records d JOIN documents.files f ON f.id=d.current_file WHERE d.id=nullif(b.data->>'customSpecsheetId','')::bigint),(SELECT d.data->>'document' FROM legacy.records d WHERE d.snapshot_id=b.snapshot_id AND d.source_table='document' AND d.source_id=nullif(b.data->>'customSpecsheetId','')::bigint),'') FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id JOIN inventory.effective b ON b.snapshot_id=m.snapshot_id AND b.source_table='billboard' AND b.source_id=m.unit_id LEFT JOIN legacy.records mk ON mk.snapshot_id=b.snapshot_id AND mk.source_table='lu_market' AND mk.source_id=nullif(b.data->>'marketId','')::bigint LEFT JOIN grid_source.import imp ON true LEFT JOIN grid_source.source loc ON loc.snapshot_id=imp.snapshot_id AND loc.source_table='location' AND loc.source_id=nullif(b.data->>'shipToLocationId','')::bigint AND loc.data->>'rowStatus'='1' LEFT JOIN crm.states st ON st.id=nullif(loc.data->>'state','')::bigint WHERE m.campaign_id=$1 AND m.row_status=1 AND (m.status=1 OR $2::bigint>0) AND ($2::bigint=0 OR m.id=$2)`, c, entry)
	if e != nil {
		return s, e
	}
	type meta struct {
		data, loc                         map[string]string
		state, key, rawMarket, marketName string
		marketFound                       bool
	}
	values := map[int64]meta{}
	for rows.Next() {
		var id, board int64
		var raw, loc []byte
		var v meta
		if e = rows.Scan(&id, &board, &raw, &loc, &v.state, &v.marketFound, &v.rawMarket, &v.marketName, &v.key); e != nil {
			break
		}
		v.data = contractValues(raw)
		v.loc = contractValues(loc)
		values[id] = v
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return s, e
	}
	for _, m := range s.PDF.Document.Markets {
		uniqueBoards := map[int64]bool{}
		known := false
		marketName := m.Name
		for _, b := range m.Boards {
			v, ok := values[b.EntryID]
			if !ok {
				continue
			}
			n := func(k string) int64 { x, _ := strconv.ParseInt(v.data[k], 10, 64); return x }
			s.Photos = append(s.Photos, models.DownloadPhoto{EntryID: b.EntryID, BoardID: b.ID, MarketID: b.MarketID, Market: v.rawMarket, Number: b.Number, Key: b.Photo.Key, Assigned: n("imageId") > 0})
			if b.Archived && entry == 0 {
				continue
			}
			if v.marketFound || entry > 0 {
				uniqueBoards[b.ID] = true
				known = true
				marketName = v.marketName
			} else {
				s.Warnings = append(s.Warnings, fmt.Sprintf("Board %d has an unresolved market and is unavailable for a market package.", b.ID))
			}
			shipping := "Pending"
			sid := n("shipToLocationId")
			if sid > 0 && len(v.loc) > 0 {
				shipping = strings.TrimSpace(strings.Join([]string{v.loc["locationName"], v.loc["address"], strings.TrimSpace(v.loc["city"] + ", " + v.state + " " + v.loc["zip"])}, "\n"))
			}
			if sid > 0 && len(v.loc) == 0 {
				s.Warnings = append(s.Warnings, fmt.Sprintf("Shipping location metadata is unavailable for board %d; the address is marked Pending.", b.ID))
			}
			if shipping == "" {
				shipping = "Pending"
			}
			key := v.key
			if !strings.HasPrefix(key, "native/") {
				key = activity.AssetKey(key)
			}
			s.Specs = append(s.Specs, models.DownloadSpec{EntryID: b.EntryID, BoardID: b.ID, MarketID: b.MarketID, Market: b.Market, Number: b.Number, Vendor: b.Vendor, Type: b.Format, Digital: b.Digital, Height: b.Height, Width: b.Width, BleedHeight: v.data["bleedHeight"], BleedWidth: v.data["bleedWidth"], PixelHeight: v.data["adHeight"], PixelWidth: v.data["adWidth"], ShippingID: sid, Shipping: shipping, CustomID: n("customSpecsheetId"), CustomKey: key})
		}
		if known {
			s.Markets = append(s.Markets, models.DownloadMarket{ID: m.ID, Name: marketName, Boards: len(uniqueBoards)})
		}
	}
	e = tx.QueryRowContext(ctx, `SELECT coalesce(min(left(grid_source.valid_date(startdate),10)),'') FROM grid_source.flight_date WHERE proposalid=$1 AND rowstatus=1`, c).Scan(&s.FlightStart)
	if e != nil {
		return s, e
	}
	sort.SliceStable(s.Markets, func(i, j int) bool {
		if s.Markets[i].Name != s.Markets[j].Name {
			return s.Markets[i].Name < s.Markets[j].Name
		}
		return s.Markets[i].ID < s.Markets[j].ID
	})
	sort.SliceStable(s.Photos, func(i, j int) bool {
		a, b := s.Photos[i], s.Photos[j]
		if a.Market != b.Market {
			return a.Market < b.Market
		}
		if a.BoardID != b.BoardID {
			return a.BoardID < b.BoardID
		}
		return a.EntryID < b.EntryID
	})
	s.DigitalDue, s.StaticDue = downloads.Due(s.FlightStart)
	s.Warnings = append(s.Warnings, s.PDF.Document.Warnings...)
	s.PDF.CollectImages()
	return s, tx.Commit()
}

// Payload is kept private; only safe summaries leave the repository.
func downloadJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
