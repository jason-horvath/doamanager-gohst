// Package migration imports immutable legacy evidence for the first read-only slice.
// It deliberately does not create login identities or perform business writes.
package migration

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/lib/pq"
)

var CoreTables = []string{"company", "contacts", "billboard", "plu_states", "lu_advertisingtype", "lu_market"}
var CampaignTables = append(append([]string{}, CoreTables...), "proposal", "flight_date", "proposal_billboard", "proposal_billboard_details", "proposal_billboard_blacklist", "lu_proposalstatus", "lu_jobstatus", "products", "users")

var MarketTables = append(append([]string{}, CampaignTables...), "proposal_market", "lu_cancellation_clause", "lu_billingTypes", "lu_billingTimes", "lu_coveragetype", "proposal_locations", "location_lists")

var ActivityTables = append(append([]string{}, MarketTables...), "activity_feed_event", "activity_feed_notification", "activity_notification_preference", "document", "insertion_order", "proposal_pop", "activity")

var Tables = append(append([]string{}, ActivityTables...), "proposal_contact", "company_default_contact", "vendorResponse", "rfp_draft", "availability", "proposal_ad_types")

func compositeSource(table string) bool {
	return table == "proposal_contact" || table == "company_default_contact" || table == "proposal_ad_types" || table == "proposal_vendor_billing_profile" || table == "mbox_export"
}
func SourceKey(table string) string {
	if table == "users" {
		return "user_id"
	}
	return "id"
}
func profile(columns map[string][]Column) (int, []string, error) {
	version, tables := 5, Tables
	if len(columns) == len(ActivityTables) {
		version, tables = 4, ActivityTables
	}
	if len(columns) == len(MarketTables) {
		version, tables = 3, MarketTables
	}
	if len(columns) == len(CampaignTables) {
		version, tables = 2, CampaignTables
	}
	if len(columns) == len(CoreTables) {
		version, tables = 1, CoreTables
	}
	if len(columns) != len(tables) {
		return 0, nil, errors.New("source table inventory is incomplete")
	}
	for _, table := range tables {
		if len(columns[table]) == 0 {
			return 0, nil, fmt.Errorf("missing columns for %s", table)
		}
	}
	return version, tables, nil
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type Column struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Charset string `json:"charset,omitempty"`
}
type Header struct {
	Kind       string              `json:"kind"`
	Version    int                 `json:"version"`
	Source     string              `json:"source"`
	CapturedAt time.Time           `json:"captured_at"`
	Columns    map[string][]Column `json:"columns"`
}
type record struct {
	Kind       string          `json:"kind"`
	Table      string          `json:"table"`
	Data       json.RawMessage `json:"data"`
	Count      int64           `json:"count"`
	SourceID   *int64          `json:"source_id,omitempty"`
	RawColumns json.RawMessage `json:"raw_columns,omitempty"`
}
type ImportResult struct {
	SnapshotID int64
	Existing   bool
	Counts     map[string]int64
}

func ExportSQL(columns map[string][]Column, now time.Time) (string, error) {
	version, tables, err := profile(columns)
	if err != nil {
		return "", err
	}
	return exportSQL(columns, now, version, "doa_manager", tables)
}

func exportSQL(columns map[string][]Column, now time.Time, version int, source string, tables []string) (string, error) {
	header, err := json.Marshal(Header{Kind: "header", Version: version, Source: source, CapturedAt: now.UTC(), Columns: columns})
	if err != nil {
		return "", err
	}
	var out strings.Builder
	// All table reads and exact counts share one InnoDB consistent snapshot.
	out.WriteString("SET SESSION TRANSACTION ISOLATION LEVEL REPEATABLE READ;\nSET SESSION TRANSACTION READ ONLY;\nSET SESSION MAX_EXECUTION_TIME=600000;\nSET time_zone='+00:00';\nSTART TRANSACTION WITH CONSISTENT SNAPSHOT;\n")
	fmt.Fprintf(&out, "SELECT CONVERT(0x%s USING utf8mb4);\n", hex.EncodeToString(header))
	for _, table := range tables {
		cols, ok := columns[table]
		if !ok || len(cols) == 0 {
			return "", fmt.Errorf("missing columns for %s", table)
		}
		parts := make([]string, 0, len(cols))
		hasID := false
		for _, column := range cols {
			if !identifier.MatchString(column.Name) {
				return "", errors.New("invalid source column")
			}
			if column.Name == SourceKey(table) {
				hasID = true
			}
			parts = append(parts, fmt.Sprintf("'%s',`%s`", column.Name, column.Name))
		}
		if !hasID && !compositeSource(table) {
			return "", errors.New("source table has no supported primary key")
		}
		extra := ""
		if source == "doa_manager_contracts" && version >= 2 {
			raw := []string{}
			for _, c := range cols {
				if c.Charset != "" {
					raw = append(raw, fmt.Sprintf("'%s',HEX(CAST(`%s` AS BINARY))", c.Name, c.Name))
				}
			}
			extra = ",'raw_columns',JSON_OBJECT(" + strings.Join(raw, ",") + ")"
		}

		if compositeSource(table) {
			order := make([]string, 0, len(cols))
			for _, col := range cols {
				order = append(order, "`"+col.Name+"`")
			}
			fmt.Fprintf(&out, "SELECT JSON_OBJECT('kind','row','table','%s','source_id',ROW_NUMBER() OVER (ORDER BY %s),'data',JSON_OBJECT(%s)%s) FROM `%s` ORDER BY %s;\n", table, strings.Join(order, ","), strings.Join(parts, ","), extra, table, strings.Join(order, ","))
		} else {
			fmt.Fprintf(&out, "SELECT JSON_OBJECT('kind','row','table','%s','data',JSON_OBJECT(%s)%s) FROM `%s` ORDER BY `%s`;\n", table, strings.Join(parts, ","), extra, table, SourceKey(table))
		}
		fmt.Fprintf(&out, "SELECT JSON_OBJECT('kind','table_end','table','%s','count',COUNT(*)) FROM `%s`;\n", table, table)
	}
	out.WriteString("SELECT JSON_OBJECT('kind','complete');\nROLLBACK;\n")
	return out.String(), nil
}

// Import uses COPY inside a single transaction; readers switch only after every
// expected table count and the final completion record are verified.
func Import(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
	result := ImportResult{Counts: map[string]int64{}}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err = io.Copy(digest, file); err != nil {
		return result, err
	}
	checksum := hex.EncodeToString(digest.Sum(nil))
	if _, err = file.Seek(0, 0); err != nil {
		return result, err
	}
	tx, err := beginImportTx(ctx, db, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// Serialize import activation without interfering with normal application reads.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230416)"); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM legacy.snapshots WHERE digest=$1", checksum).Scan(&result.SnapshotID)
	if err == nil {
		result.Existing = true
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	verifiedDigest := sha256.New()
	scanner := bufio.NewScanner(io.TeeReader(file, verifiedDigest))
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	if !scanner.Scan() {
		return result, errors.New("snapshot header missing")
	}
	var header Header
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil || header.Kind != "header" || (header.Version != 1 && header.Version != 2 && header.Version != 3 && header.Version != 4 && header.Version != 5) || header.Source != "doa_manager" || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported snapshot header")
	}
	version, tables, err := profile(header.Columns)
	if err != nil || version != header.Version {
		return result, errors.New("snapshot profile does not match its version")
	}
	if _, err = ExportSQL(header.Columns, header.CapturedAt); err != nil {
		return result, err
	}
	var currentVersion int
	var currentCaptured time.Time
	err = tx.QueryRowContext(ctx, `SELECT coalesce((s.metadata->>'version')::integer,1),s.captured_at FROM legacy.snapshots s JOIN legacy.current_snapshot c ON c.snapshot_id=s.id`).Scan(&currentVersion, &currentCaptured)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && (header.Version < currentVersion || header.CapturedAt.Before(currentCaptured)) {
		return result, errors.New("an older or narrower snapshot cannot replace the active snapshot")
	}
	metadata := append([]byte(nil), scanner.Bytes()...)
	if err = tx.QueryRowContext(ctx, "INSERT INTO legacy.snapshots(digest,source,captured_at,metadata) VALUES($1,$2,$3,$4) RETURNING id", checksum, header.Source, header.CapturedAt, string(metadata)).Scan(&result.SnapshotID); err != nil {
		return result, err
	}
	statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("legacy", "records", "snapshot_id", "source_table", "source_id", "data"))
	if err != nil {
		return result, err
	}
	defer statement.Close()
	tableIndex := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("data after snapshot completion")
		}
		var row record
		if err = json.Unmarshal(scanner.Bytes(), &row); err != nil {
			return result, errors.New("invalid snapshot record")
		}
		switch row.Kind {
		case "row":
			if tableIndex >= len(tables) || row.Table != tables[tableIndex] {
				return result, errors.New("unexpected source table order")
			}
			var values map[string]json.RawMessage
			if err = json.Unmarshal(row.Data, &values); err != nil {
				return result, errors.New("invalid source row")
			}
			rawID, ok := values[SourceKey(row.Table)]
			if compositeSource(row.Table) && row.SourceID != nil {
				rawID = []byte(fmt.Sprint(*row.SourceID))
				ok = true
			}
			if !ok || string(rawID) == "null" {
				return result, errors.New("missing source identity")
			}
			var sourceID int64
			if err = json.Unmarshal(rawID, &sourceID); err != nil || sourceID < 0 {
				return result, errors.New("invalid source identity")
			}
			if _, err = statement.ExecContext(ctx, result.SnapshotID, row.Table, sourceID, string(row.Data)); err != nil {
				return result, fmt.Errorf("staging %s failed: %w", row.Table, err)
			}
			result.Counts[row.Table]++
		case "table_end":
			if tableIndex >= len(tables) || row.Table != tables[tableIndex] || row.Count != result.Counts[row.Table] {
				return result, errors.New("source row count does not reconcile")
			}
			result.Counts[row.Table] = row.Count
			tableIndex++
		case "complete":
			if tableIndex != len(tables) {
				return result, errors.New("snapshot is incomplete")
			}
			complete = true
		default:
			return result, errors.New("unknown snapshot record")
		}
	}
	if err = scanner.Err(); err != nil {
		return result, err
	}
	if !complete {
		return result, errors.New("snapshot completion missing")
	}
	if hex.EncodeToString(verifiedDigest.Sum(nil)) != checksum {
		return result, errors.New("snapshot changed while being imported")
	}
	if _, err = statement.ExecContext(ctx); err != nil {
		return result, err
	}
	if err = statement.Close(); err != nil {
		return result, err
	}
	counts, err := json.Marshal(result.Counts)
	if err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE legacy.snapshots SET counts=$1 WHERE id=$2", string(counts), result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO legacy.current_snapshot(singleton,snapshot_id) VALUES(true,$1) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=EXCLUDED.snapshot_id", result.SnapshotID); err != nil {
		return result, err
	}

	// Newly copied snapshot IDs have no distribution statistics. Without this,
	// nested loops can rescan every inventory row for every board (billions of reads).
	for _, relation := range []string{"legacy.records", "legacy.snapshots", "legacy.current_snapshot"} {
		if _, err = tx.ExecContext(ctx, "ANALYZE "+relation); err != nil {
			return result, err
		}
	}
	if _, err = tx.ExecContext(ctx, "SELECT crm.seed_from_snapshot($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT legacy.build_directory($1)", result.SnapshotID); err != nil {
		return result, err
	}
	for _, relation := range []string{"readmodel.companies", "readmodel.contacts", "readmodel.inventory"} {
		if _, err = tx.ExecContext(ctx, "ANALYZE "+relation); err != nil {
			return result, err
		}
	}
	if _, err = tx.ExecContext(ctx, "SELECT legacy.build_campaigns($1)", result.SnapshotID); err != nil {
		return result, err
	}
	for _, relation := range []string{"readmodel.campaigns", "readmodel.campaign_media", "readmodel.campaign_flights", "readmodel.campaign_blacklist"} {
		if _, err = tx.ExecContext(ctx, "ANALYZE "+relation); err != nil {
			return result, err
		}
	}
	if _, err = tx.ExecContext(ctx, "SELECT campaign.check_source($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT campaign_media.check_source($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT campaign.seed_briefs($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT legacy.build_campaign_context($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT activity.seed_from_snapshot($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT rfp.seed_from_snapshot($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT inventory.check_source($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT inventory.refresh($1)", result.SnapshotID); err != nil {
		return result, err
	}
	for _, relation := range []string{"legacy.records", "legacy.current_snapshot", "legacy.snapshots", "readmodel.companies", "readmodel.contacts", "readmodel.inventory", "readmodel.campaigns", "readmodel.campaign_flights", "readmodel.campaign_media", "readmodel.campaign_blacklist", "readmodel.campaign_people", "readmodel.campaign_products", "readmodel.campaign_stages", "readmodel.markets", "readmodel.inventory_markets", "readmodel.campaign_markets", "readmodel.campaign_context", "readmodel.location_lists", "readmodel.campaign_locations", "activity.events", "activity.event_entities", "activity.entities", "activity.notifications", "activity.preferences", "readmodel.activity_documents", "readmodel.activity_orders", "readmodel.activity_pop", "readmodel.activity_tasks"} {
		if _, err = tx.ExecContext(ctx, "ANALYZE "+relation); err != nil {
			return result, err
		}
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
