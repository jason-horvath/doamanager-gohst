package migration

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lib/pq"
	"io"
	"os"
	"sort"
	"time"
)

type geographyColumn struct {
	Name    string          `json:"name"`
	Type    string          `json:"type"`
	Charset *string         `json:"charset"`
	Primary json.RawMessage `json:"primary"`
}
type geographyHeader struct {
	Kind       string                       `json:"kind"`
	Version    int                          `json:"version"`
	Source     string                       `json:"source"`
	CapturedAt time.Time                    `json:"captured_at"`
	Columns    map[string][]geographyColumn `json:"columns"`
	Counts     map[string]int64             `json:"counts"`
}

func geometryEWKB(data []byte, srid uint32) (string, error) {
	if len(data) < 9 || data[0] > 1 {
		return "", errors.New("invalid source geometry WKB")
	}
	var order binary.ByteOrder = binary.BigEndian
	if data[0] == 1 {
		order = binary.LittleEndian
	}
	kind := order.Uint32(data[1:5])
	if kind != 3 && kind != 6 {
		return "", errors.New("only full Polygon/MultiPolygon boundaries are accepted")
	}
	out := make([]byte, len(data)+4)
	out[0] = data[0]
	order.PutUint32(out[1:5], kind|0x20000000)
	order.PutUint32(out[5:9], srid)
	copy(out[9:], data[5:])
	return hex.EncodeToString(out), nil
}
func ImportGeography(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
	result := ImportResult{Counts: map[string]int64{}}
	file, e := os.Open(path)
	if e != nil {
		return result, e
	}
	defer file.Close()
	hash := sha256.New()
	if _, e = io.Copy(hash, file); e != nil {
		return result, e
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	var existingCounts []byte
	if err := db.QueryRowContext(ctx, `SELECT id,counts FROM geodata.snapshots WHERE digest=$1`, digest).Scan(&result.SnapshotID, &existingCounts); err == nil {
		result.Existing = true
		json.Unmarshal(existingCounts, &result.Counts)
		return result, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}

	if _, e = file.Seek(0, 0); e != nil {
		return result, e
	}
	verified := sha256.New()
	input, e := gzip.NewReader(io.TeeReader(file, verified))
	if e != nil {
		return result, e
	}
	defer input.Close()
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 128<<10), 32<<20)
	if !scanner.Scan() {
		return result, errors.New("geography header missing")
	}
	headerBytes := append([]byte(nil), scanner.Bytes()...)
	var header geographyHeader
	if json.Unmarshal(headerBytes, &header) != nil || header.Kind != "header" || header.Source != "doa_map_data" || header.Version != 1 || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported geography archive")
	}
	if header.Counts == nil {
		// Older complete exports recorded exact counts in their table-end records.
		// Derive those without rewriting the preserved source artifact.
		expected := map[string]int64{}
		done := false
		for scanner.Scan() {
			var end struct {
				Kind  string `json:"kind"`
				Table string `json:"table"`
				Count int64  `json:"count"`
			}
			if json.Unmarshal(scanner.Bytes(), &end) != nil {
				return result, errors.New("invalid geography archive")
			}
			if end.Kind == "table_end" {
				if _, exists := expected[end.Table]; exists {
					return result, errors.New("duplicate geography footer")
				}
				expected[end.Table] = end.Count
			}
			if end.Kind == "complete" {
				done = true
			}
		}
		if err := scanner.Err(); err != nil {
			return result, err
		}
		if !done || len(expected) != len(header.Columns) {
			return result, errors.New("truncated geography archive")
		}
		header.Counts = expected
		input.Close()
		if _, err := file.Seek(0, 0); err != nil {
			return result, err
		}
		verified.Reset()
		input, e = gzip.NewReader(io.TeeReader(file, verified))
		if e != nil {
			return result, e
		}
		defer input.Close()
		scanner = bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 128<<10), 32<<20)
		if !scanner.Scan() {
			return result, errors.New("missing geography header")
		}
	}
	if len(header.Columns) != len(header.Counts) {
		return result, errors.New("full geography counts required")
	}
	tables := []string{}
	for name, columns := range header.Columns {
		if len(columns) == 0 {
			return result, errors.New("empty source column inventory")
		}
		tables = append(tables, name)
		if _, ok := header.Counts[name]; !ok {
			return result, errors.New("missing geography count")
		}
	}
	sort.Strings(tables)
	for _, name := range []string{"geo_dataset", "geo_area", "geo_membership", "geo_import_issue", "geo_publication", "zip_coord"} {
		if _, ok := header.Columns[name]; !ok {
			return result, fmt.Errorf("required geography source table %s missing", name)
		}
	}
	tx, e := beginImportTx(ctx, db, nil)
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230450)`); e != nil {
		return result, e
	}
	e = tx.QueryRowContext(ctx, `SELECT id FROM geodata.snapshots WHERE digest=$1`, digest).Scan(&result.SnapshotID)
	if e == nil {
		result.Existing = true
		return result, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return result, e
	}
	var previous time.Time
	e = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM geodata.publication p JOIN geodata.snapshots s ON s.id=p.snapshot_id WHERE p.id`).Scan(&previous)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return result, e
	}
	if e == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older geography cannot replace the current source")
	}
	counts, _ := json.Marshal(header.Counts)
	if e = tx.QueryRowContext(ctx, `INSERT INTO geodata.snapshots(digest,source,captured_at,metadata,counts)VALUES($1,$2,$3,$4,$5)RETURNING id`, digest, header.Source, header.CapturedAt, string(headerBytes), string(counts)).Scan(&result.SnapshotID); e != nil {
		return result, e
	}
	copyRows, e := tx.PrepareContext(ctx, pq.CopyInSchema("geodata", "records", "snapshot_id", "source_table", "source_key", "data", "shape", "shape_sha256", "shape_order"))
	if e != nil {
		return result, e
	}
	defer copyRows.Close()
	tableIndex := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("records after geography completion")
		}
		var row struct {
			Kind  string                     `json:"kind"`
			Table string                     `json:"table"`
			Key   map[string]json.RawMessage `json:"key"`
			Data  json.RawMessage            `json:"data"`
			Count int64                      `json:"count"`
		}
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return result, errors.New("invalid geography record")
		}
		switch row.Kind {
		case "row":
			if tableIndex >= len(tables) || row.Table != tables[tableIndex] {
				return result, errors.New("geography tables out of order")
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(row.Data, &values) != nil || len(values) != len(header.Columns[row.Table]) {
				return result, errors.New("geography fields differ from source inventory")
			}
			key := map[string]json.RawMessage{}
			for _, column := range header.Columns[row.Table] {
				value, ok := values[column.Name]
				if !ok {
					return result, errors.New("missing geography source field")
				}
				if string(column.Primary) == "true" || string(column.Primary) == "1" {
					if string(value) == "null" {
						return result, errors.New("null source primary key")
					}
					key[column.Name] = value
				}
			}
			canonical, _ := json.Marshal(key)
			provided, _ := json.Marshal(row.Key)
			if string(canonical) != string(provided) || len(key) == 0 {
				return result, errors.New("source geography identity mismatch")
			}
			var shape, shapeHash, shapeOrder any
			if row.Table == "geo_area" {
				var geometry struct {
					SRID uint32 `json:"srid"`
					WKB  string `json:"wkb"`
				}
				if json.Unmarshal(values["shape"], &geometry) != nil || geometry.SRID != 4326 {
					return result, errors.New("geography SRID must be 4326")
				}
				wkb, err := base64.StdEncoding.DecodeString(geometry.WKB)
				if err != nil {
					return result, errors.New("invalid geometry encoding")
				}
				encoded, err := geometryEWKB(wkb, geometry.SRID)
				if err != nil {
					return result, err
				}
				sum := sha256.Sum256(wkb)
				shape = encoded
				shapeHash = hex.EncodeToString(sum[:])
				shapeOrder = int(wkb[0])
				delete(values, "shape")
				row.Data, e = json.Marshal(values)
				if e != nil {
					return result, e
				}
			}
			if _, e = copyRows.ExecContext(ctx, result.SnapshotID, row.Table, string(canonical), string(row.Data), shape, shapeHash, shapeOrder); e != nil {
				return result, e
			}
			result.Counts[row.Table]++
		case "table_end":
			if tableIndex >= len(tables) || row.Table != tables[tableIndex] || row.Count != result.Counts[row.Table] || row.Count != header.Counts[row.Table] {
				return result, errors.New("geography source row count mismatch")
			}
			result.Counts[row.Table] = row.Count
			tableIndex++
		case "complete":
			if tableIndex != len(tables) {
				return result, errors.New("incomplete geography inventory")
			}
			complete = true
		default:
			return result, errors.New("unknown geography record")
		}
	}
	if e = scanner.Err(); e != nil {
		return result, e
	}
	if !complete {
		return result, errors.New("truncated geography archive")
	}
	if hex.EncodeToString(verified.Sum(nil)) != digest {
		return result, errors.New("geography file changed during import")
	}
	if _, e = copyRows.ExecContext(ctx); e != nil {
		return result, e
	}
	if e = copyRows.Close(); e != nil {
		return result, e
	}
	var mismatches int64
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM geodata.records WHERE snapshot_id=$1 AND source_table='geo_area' AND encode(sha256(ST_AsBinary(shape,CASE shape_order WHEN 0 THEN 'XDR' ELSE 'NDR' END)),'hex')<>shape_sha256`, result.SnapshotID).Scan(&mismatches); e != nil {
		return result, e
	}
	if mismatches != 0 {
		return result, errors.New("full geometry byte reconciliation differs")
	}
	var publication []byte
	var dataset sql.NullInt64
	e = tx.QueryRowContext(ctx, `SELECT p.data,(d.data->>'id')::bigint FROM geodata.records p LEFT JOIN geodata.records d ON d.snapshot_id=p.snapshot_id AND d.source_table='geo_dataset' AND d.data->>'id'=p.data->>'dataset_id' AND d.data->>'status'='ready' WHERE p.snapshot_id=$1 AND p.source_table='geo_publication' AND p.data->>'id'='1'`, result.SnapshotID).Scan(&publication, &dataset)
	if errors.Is(e, sql.ErrNoRows) {
		publication = []byte(`{}`)
		e = nil
	}
	if e != nil {
		return result, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO geodata.publication(id,snapshot_id,dataset_id,source_publication)VALUES(true,$1,$2,$3) ON CONFLICT(id)DO UPDATE SET snapshot_id=excluded.snapshot_id,dataset_id=excluded.dataset_id,source_publication=excluded.source_publication,revision=geodata.publication.revision+1`, result.SnapshotID, dataset, string(publication)); e != nil {
		return result, e
	}
	if e = tx.Commit(); e != nil {
		return result, e
	}
	_, e = db.ExecContext(ctx, `ANALYZE geodata.records`)
	return result, e
}
