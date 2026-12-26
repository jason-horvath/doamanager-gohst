// Package mailarchive imports immutable source mail evidence, never dispatchable jobs.
package mailarchive

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lib/pq"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var Tables = []string{"email_queue", "mass_email_queue", "lu_emailtype", "documentlookup", "document", "contacts", "users", "company"}

type Record struct {
	Kind     string           `json:"kind"`
	Table    string           `json:"table"`
	Data     json.RawMessage  `json:"data"`
	Count    int64            `json:"count"`
	SHA      string           `json:"sha256"`
	Counts   map[string]int64 `json:"counts"`
	Source   string           `json:"source"`
	Version  int              `json:"version"`
	Captured time.Time        `json:"captured_at"`
}
type Manifest struct {
	SHA        string
	Header     json.RawMessage
	Captured   time.Time
	Counts     map[string]int64
	Rows       int64
	Identities map[string]map[int64]map[string]json.RawMessage
}

func number(v json.RawMessage) int64 {
	var n json.Number
	if json.Unmarshal(v, &n) != nil {
		return 0
	}
	i, _ := strconv.ParseInt(n.String(), 10, 64)
	return i
}
func value(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	if string(v) == "null" {
		return ""
	}
	return string(v)
}
func scan(path string, visit func([]byte, Record) error) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	g, e := gzip.NewReader(f)
	if e != nil {
		return e
	}
	defer g.Close()
	s := bufio.NewScanner(g)
	s.Buffer(make([]byte, 64<<10), 8<<20)
	for s.Scan() {
		raw := append([]byte(nil), s.Bytes()...)
		var r Record
		if e = json.Unmarshal(raw, &r); e != nil {
			return errors.New("Invalid archive record")
		}
		if e = visit(raw, r); e != nil {
			return e
		}
	}
	return s.Err()
}

// Verify all bytes, SQL counts, table boundaries and monotonic identities before any import write.
func Verify(path string) (Manifest, error) {
	m := Manifest{Counts: map[string]int64{}, Identities: map[string]map[int64]map[string]json.RawMessage{}}
	counts := map[string]int64{}
	ends := map[string]bool{}
	last := map[string]int64{}
	complete := false
	hash := sha256.New()
	allowed := map[string]bool{}
	for _, t := range Tables {
		allowed[t] = true
	}
	e := scan(path, func(raw []byte, r Record) error {
		if complete {
			return errors.New("Trailing content after complete archive")
		}
		switch r.Kind {
		case "header":
			if len(m.Header) > 0 || m.Rows > 0 || r.Source != "doa_manager_mail_archive" || r.Version != 1 || r.Captured.IsZero() {
				return errors.New("Invalid archive header")
			}
			m.Header = raw
			m.Captured = r.Captured
		case "row":
			if len(m.Header) == 0 || !allowed[r.Table] || ends[r.Table] {
				return errors.New("Unexpected archive table")
			}
			var d map[string]json.RawMessage
			if json.Unmarshal(r.Data, &d) != nil {
				return errors.New("Invalid source payload")
			}
			key := "id"
			if r.Table == "users" {
				key = "user_id"
			}
			id := number(d[key])
			if id < 1 || id <= last[r.Table] {
				return errors.New("Source identities must be unique and increasing")
			}
			last[r.Table] = id
			counts[r.Table]++
			m.Rows++
			hash.Write(raw)
			hash.Write([]byte{'\n'})
			if r.Table == "contacts" || r.Table == "users" || r.Table == "company" || r.Table == "lu_emailtype" {
				if m.Identities[r.Table] == nil {
					m.Identities[r.Table] = map[int64]map[string]json.RawMessage{}
				}
				m.Identities[r.Table][id] = d
			}
		case "table_end":
			if !allowed[r.Table] || ends[r.Table] || r.Count != counts[r.Table] {
				return errors.New("Archive SQL count mismatch")
			}
			ends[r.Table] = true
		case "complete":
			m.SHA = hex.EncodeToString(hash.Sum(nil))
			if m.SHA != r.SHA {
				return errors.New("Archive checksum mismatch")
			}
			for _, t := range Tables {
				v, ok := r.Counts[t]
				if !ok || !ends[t] || counts[t] != v {
					return errors.New("Incomplete archive")
				}
				m.Counts[t] = v
			}
			complete = true
		default:
			return errors.New("Unknown archive record")
		}
		return nil
	})
	if e == nil && (!complete || len(m.Header) == 0) {
		e = errors.New("Archive missing final verification")
	}
	return m, e
}
func date(raw string) any {
	if raw == "" || strings.HasPrefix(raw, "0000") {
		return nil
	}
	base, fraction, hasFraction := strings.Cut(raw, ".")
	if hasFraction {
		if len(fraction) < 1 || len(fraction) > 6 {
			return nil
		}
		for _, r := range fraction {
			if r < '0' || r > '9' {
				return nil
			}
		}
	}
	loc, _ := time.LoadLocation("America/New_York")
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, e := time.ParseInLocation(layout, base, loc); e == nil && t.Format(layout) == base {
			if hasFraction {
				n, _ := strconv.ParseInt(fraction+strings.Repeat("0", 9-len(fraction)), 10, 64)
				t = t.Add(time.Duration(n))
			}
			return t
		}
	}
	return nil
}

var compressors = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed); return w }}

func compress(raw []byte) ([]byte, error) {
	var b bytes.Buffer
	w := compressors.Get().(*gzip.Writer)
	defer compressors.Put(w)
	w.Reset(&b)
	if _, e := w.Write(raw); e != nil {
		return nil, e
	}
	if e := w.Close(); e != nil {
		return nil, e
	}
	return b.Bytes(), nil
}

func metadata(m Manifest, snapshot int64, r Record) ([]any, []byte, error) {
	var d map[string]json.RawMessage
	if e := json.Unmarshal(r.Data, &d); e != nil {
		return nil, nil, e
	}
	n := func(k string) int64 { return number(d[k]) }
	s := func(k string) string { return value(d[k]) }
	id := n("id")
	contact := m.Identities["contacts"][n("contactId")]
	co := n("companyId")
	if co == 0 {
		co = number(contact["companyId"])
	}
	recipient := strings.TrimSpace(value(contact["firstname"]) + " " + value(contact["lastname"]))
	if n("employeeId") > 0 {
		u := m.Identities["users"][n("employeeId")]
		recipient = strings.TrimSpace(value(u["firstname"]) + " " + value(u["lastname"]))
	}
	actor := m.Identities["users"][n("userId")]
	actorName := strings.TrimSpace(value(actor["firstname"]) + " " + value(actor["lastname"]))
	if actorName == "" {
		actorName = "Unknown source actor"
	}
	state := "legacy_pending"
	if date(s("datetimeSent")) != nil {
		state = "legacy_sent"
	}
	if n("permanentFail") == 1 {
		state = "legacy_failed"
	}
	if n("rowStatus") != 1 {
		state = "legacy_deleted"
	}
	h := sha256.Sum256(r.Data)
	compressed, e := compress(r.Data)
	if e != nil {
		return nil, nil, e
	}
	row := []any{snapshot, id, n("proposalId"), co, n("contactId"), n("emailTypeId"), n("parentId"), n("massMessageId"), recipient, s("to"), value(m.Identities["company"][co]["companyName"]), value(m.Identities["lu_emailtype"][n("emailTypeId")]["content"]), s("subject"), s("fromName"), s("fromEmail"), s("cc"), actorName, state, n("failedAttempts"), date(s("datetimeQueued")), date(s("datetimeDesired")), date(s("datetimeSent")), date(s("datetimeOpen")), hex.EncodeToString(h[:]), len(r.Data)}
	return row, compressed, nil
}

type Result struct {
	Snapshot int64  `json:"snapshot"`
	Messages int64  `json:"messages"`
	Rows     int64  `json:"rows"`
	SHA      string `json:"sha256"`
	Resumed  bool   `json:"resumed"`
	Complete bool   `json:"complete"`
}

// Import resumes only a byte-verified identical snapshot; activation follows independently reconciled counts.
func Import(ctx context.Context, db *sql.DB, path string, actor int64) (Result, error) {
	m, e := Verify(path)
	if e != nil {
		return Result{}, e
	}
	out := Result{Rows: m.Rows, Messages: m.Counts["email_queue"], SHA: m.SHA}
	conn, e := db.Conn(ctx)
	if e != nil {
		return out, e
	}
	defer conn.Close()
	if _, e = conn.ExecContext(ctx, `SELECT pg_advisory_lock(617230520)`); e != nil {
		return out, e
	}
	defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(617230520)`)
	if actor > 0 {
		var valid bool
		e = conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=$1 AND u.active AND r.name='admin')`, actor).Scan(&valid)
		if e != nil || !valid {
			return out, errors.New("Import actor must be an active administrator")
		}
	}
	counts, _ := json.Marshal(m.Counts)
	var state string
	var processed int64
	e = conn.QueryRowContext(ctx, `SELECT id,state,processed FROM mail_archive.snapshots WHERE digest=$1`, m.SHA).Scan(&out.Snapshot, &state, &processed)
	if e == sql.ErrNoRows {
		e = conn.QueryRowContext(ctx, `INSERT INTO mail_archive.snapshots(digest,metadata,counts,state,captured_at,imported_by)VALUES($1,$2,$3,'loading',$4,nullif($5,0))RETURNING id`, m.SHA, string(m.Header), string(counts), m.Captured, actor).Scan(&out.Snapshot)
	} else if e == nil {
		out.Resumed = true
	}
	if e != nil {
		return out, e
	}
	if state == "failed" {
		return out, errors.New("This import failed content verification and cannot be resumed")
	}
	if state == "complete" {
		out.Complete = true
		return out, nil
	}
	batch := []Record{}
	seen := int64(0)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		tx, e := conn.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		defer tx.Rollback()
		msg, e := tx.PrepareContext(ctx, pq.CopyInSchema("mail_archive", "messages", "snapshot_id", "id", "campaign_id", "company_id", "contact_id", "type_id", "parent_id", "batch_id", "recipient", "email", "vendor", "type_label", "subject", "from_name", "from_email", "cc", "source_actor", "state", "attempts", "queued_at", "desired_at", "sent_at", "opened_at", "digest", "raw_bytes"))
		if e != nil {
			return e
		}
		defer msg.Close()
		cold := [][]any{}
		refs := []Record{}
		for _, r := range batch {
			if r.Table != "email_queue" {
				refs = append(refs, r)
				continue
			}
			row, compressed, err := metadata(m, out.Snapshot, r)
			if err != nil {
				return err
			}
			if _, e = msg.ExecContext(ctx, row...); e != nil {
				return e
			}
			cold = append(cold, []any{out.Snapshot, row[1], compressed})
		}
		if _, e = msg.ExecContext(ctx); e != nil {
			return e
		}
		if e = msg.Close(); e != nil {
			return e
		}
		for _, spec := range []struct {
			table   string
			columns []string
			rows    [][]any
		}{{"contents", []string{"snapshot_id", "id", "compressed"}, cold}} {
			stmt, err := tx.PrepareContext(ctx, pq.CopyInSchema("mail_archive", spec.table, spec.columns...))
			if err != nil {
				return err
			}
			for _, row := range spec.rows {
				if _, e = stmt.ExecContext(ctx, row...); e != nil {
					stmt.Close()
					return e
				}
			}
			_, e = stmt.ExecContext(ctx)
			closeErr := stmt.Close()
			if e != nil {
				return e
			}
			if closeErr != nil {
				return closeErr
			}
		}
		ref, e := tx.PrepareContext(ctx, pq.CopyInSchema("mail_archive", "records", "snapshot_id", "kind", "id", "data"))
		if e != nil {
			return e
		}
		for _, r := range refs {
			var d map[string]json.RawMessage
			json.Unmarshal(r.Data, &d)
			key := "id"
			if r.Table == "users" {
				key = "user_id"
			}
			if _, e = ref.ExecContext(ctx, out.Snapshot, r.Table, number(d[key]), string(r.Data)); e != nil {
				ref.Close()
				return e
			}
		}
		_, e = ref.ExecContext(ctx)
		ref.Close()
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE mail_archive.snapshots SET processed=$2 WHERE id=$1 AND state='loading'`, out.Snapshot, seen); e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		batch = nil
		return nil
	}
	secondHash := sha256.New()
	e = scan(path, func(raw []byte, r Record) error {
		if r.Kind != "row" {
			return nil
		}
		secondHash.Write(raw)
		secondHash.Write([]byte{'\n'})
		seen++
		if seen <= processed {
			return nil
		}
		batch = append(batch, r)
		if len(batch) >= 500 {
			return flush()
		}
		return nil
	})
	if e != nil {
		return out, e
	}
	if e = flush(); e != nil {
		return out, e
	}
	if hex.EncodeToString(secondHash.Sum(nil)) != m.SHA || seen != m.Rows {
		conn.ExecContext(ctx, `UPDATE mail_archive.snapshots SET state='failed'WHERE id=$1 AND state='loading'`, out.Snapshot)
		return out, errors.New("Source changed during import; incomplete evidence is isolated")
	}
	tx, e := conn.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	var messages, contents int64
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT count(*)FROM mail_archive.messages WHERE snapshot_id=$1),(SELECT count(*)FROM mail_archive.contents WHERE snapshot_id=$1)`, out.Snapshot).Scan(&messages, &contents); e != nil {
		return out, e
	}
	if messages != m.Counts["email_queue"] || contents != messages {
		return out, errors.New("Imported message/body counts differ")
	}
	for _, table := range Tables {
		if table == "email_queue" {
			continue
		}
		var count int64
		if e = tx.QueryRowContext(ctx, `SELECT count(*)FROM mail_archive.records WHERE snapshot_id=$1 AND kind=$2`, out.Snapshot, table).Scan(&count); e != nil {
			return out, e
		}
		if count != m.Counts[table] {
			return out, fmt.Errorf("Imported %s count differs", table)
		}
	}
	if _, e = tx.ExecContext(ctx, `UPDATE mail_archive.snapshots SET state='complete',completed_at=clock_timestamp()WHERE id=$1 AND processed=$2;`, out.Snapshot, m.Rows); e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_archive.current(id,snapshot_id)VALUES(true,$1)ON CONFLICT(id)DO UPDATE SET snapshot_id=excluded.snapshot_id`, out.Snapshot); e != nil {
		return out, e
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	out.Complete = true
	return out, nil
}
func Decode(compressed []byte, limit int) (json.RawMessage, error) {
	g, e := gzip.NewReader(bytes.NewReader(compressed))
	if e != nil {
		return nil, e
	}
	defer g.Close()
	raw, e := io.ReadAll(io.LimitReader(g, int64(limit)+1))
	if e != nil || len(raw) > limit {
		return nil, errors.New("Archived content exceeds detail limit")
	}
	return raw, nil
}
