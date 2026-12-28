package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/integrationconfig"
	"gohst/app/models"
	"gohst/app/services"
	"os"
	"strings"
	"sync"
	"testing"
)

type probeFixture struct {
	mu    sync.Mutex
	calls int
	last  map[string]string
}

func (g *probeFixture) Validate(provider string, v map[string]string) error {
	if provider == "gemini" && v["gemini_api_key"] == "" {
		return errors.New("Gemini key is required")
	}
	return nil
}
func (g *probeFixture) Run(_ context.Context, provider string, v map[string]string) integrationconfig.ProbeResult {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	g.last = map[string]string{}
	for k, x := range v {
		g.last[k] = x
	}
	if provider == "signal" && strings.Contains(v["signal_url"], "8092") {
		return integrationconfig.ProbeResult{State: "failed", Summary: "The entered Signal service could not be reached."}
	}
	return integrationconfig.ProbeResult{State: "passed", Summary: "Fixture validation passed without saving."}
}
func TestIntegrationProbes(t *testing.T) {
	dsn := os.Getenv("DOA_INTEGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("Run scripts/verify_integration_probes.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var name string
	must(db.QueryRow(`SELECT current_database()`).Scan(&name))
	if !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("Disposable database required")
	}
	serial := 0
	newAdmin := func() models.StaffProfile {
		t.Helper()
		serial++
		a := models.StaffProfile{Role: "admin", FirstName: "Probe", LastName: "Tester"}
		must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id)VALUES('Probe','Tester',$1,'fixture-only',(SELECT id FROM roles WHERE name='admin'))RETURNING id,auth_version`, fmt.Sprintf("integration-probe-%d@example.invalid", serial)).Scan(&a.ID, &a.AuthVersion))
		return a
	}
	_, e = db.Exec(`INSERT INTO roles(name)VALUES('admin')ON CONFLICT DO NOTHING`)
	must(e)
	a := newAdmin()
	vault, e := integrationconfig.LoadVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "", false)
	must(e)
	repo := NewIntegrationSettings(db)
	settings := services.NewIntegrationSettingsService(repo, vault, map[string]string{}, true)
	const saved = "saved-private-credential"
	const entered = "entered-private-credential"
	p, e := settings.Page(ctx, a)
	must(e)
	_, e = settings.Save(ctx, a, integrationconfig.Command{Revision: p.Revision, RequestKey: "probe-fixture-saved-baseline", Values: map[string]string{"signal_url": "http://127.0.0.1:8091", "signal_model": "board-ranker-v1", "gemini_model": "saved-model"}, Secrets: map[string]string{"gemini_api_key": saved, "maps_static_key": saved, "geocodio_api_key": saved}})
	must(e)
	original, e := repo.Load(ctx)
	must(e)
	g := &probeFixture{}
	probes := services.NewIntegrationProbeService(settings, NewIntegrationProbes(db), g)
	sequence := 0
	command := func(provider string) integrationconfig.ProbeCommand {
		sequence++
		return integrationconfig.ProbeCommand{Provider: provider, Command: integrationconfig.Command{Revision: original.Revision, RequestKey: fmt.Sprintf("integration-probe-command-%d", sequence), Values: map[string]string{}, Secrets: map[string]string{}}}
	}
	signal := command("signal")
	signal.Values["signal_url"] = "http://127.0.0.1:8092"
	result, e := probes.Test(ctx, a, signal)
	must(e)
	if result.State != "failed" || g.last["signal_url"] != "http://127.0.0.1:8092" {
		t.Fatal("Unsaved service URL was not used")
	}
	before := g.calls
	again, e := probes.Test(ctx, a, signal)
	must(e)
	if !again.Duplicate || again.ID != result.ID || g.calls != before {
		t.Fatal("Duplicate test repeated network work")
	}
	changed := signal
	changed.Values = map[string]string{"signal_url": "http://127.0.0.1:8093"}
	if _, e = probes.Test(ctx, a, changed); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Changed repeated command accepted", e)
	}
	model := command("gemini")
	model.Values["gemini_model"] = "draft-model"
	model.Secrets["gemini_api_key"] = entered
	result, e = probes.Test(ctx, a, model)
	must(e)
	if g.last["gemini_api_key"] != entered || g.last["gemini_model"] != "draft-model" || result.Sources["gemini_api_key"] != "entered in form" {
		t.Fatal("Unsaved credential/model not used")
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), entered) {
		t.Fatal("Response leaked key")
	}
	blank := command("gemini")
	blank.Secrets["gemini_api_key"] = ""
	_, e = probes.Test(ctx, newAdmin(), blank)
	must(e)
	if g.last["gemini_api_key"] != saved {
		t.Fatal("Blank did not retain saved secret")
	}
	clear := command("gemini")
	clear.Clear = []string{"gemini_api_key"}
	before = g.calls
	if _, e = probes.Test(ctx, newAdmin(), clear); e == nil || g.calls != before {
		t.Fatal("Explicit clear sent stale saved credential")
	}
	overrideSettings := services.NewIntegrationSettingsService(repo, vault, map[string]string{"DOA_GEMINI_API_KEY": "deployment-only-private"}, true)
	overridden := services.NewIntegrationProbeService(overrideSettings, NewIntegrationProbes(db), g)
	overrideCmd := command("gemini")
	overrideCmd.Secrets["gemini_api_key"] = entered
	result, e = overridden.Test(ctx, newAdmin(), overrideCmd)
	must(e)
	if g.last["gemini_api_key"] != "deployment-only-private" || result.Sources["gemini_api_key"] != "deployment override" {
		t.Fatal("Override precedence changed")
	}
	paid := command("maps_static")
	before = g.calls
	if _, e = probes.Test(ctx, a, paid); e == nil || g.calls != before {
		t.Fatal("Paid sample without acknowledgment dispatched")
	}
	paid.CostAcknowledged = true
	_, e = probes.Test(ctx, a, paid)
	must(e)
	geocode := command("geocodio")
	geocode.CostAcknowledged = true
	_, e = probes.Test(ctx, a, geocode)
	must(e)
	tx, e := db.Begin()
	must(e)
	used, e := geocodingUsed(ctx, tx)
	tx.Rollback()
	must(e)
	if used != 1 {
		t.Fatal("Sample not counted in shared geocoding allowance", used)
	}
	quota := command("geocodio")
	quota.CostAcknowledged = true
	quota.Values["geocoding_daily_limit"] = "1"
	before = g.calls
	if _, e = probes.Test(ctx, newAdmin(), quota); e == nil || g.calls != before {
		t.Fatal("Geocoding daily limit bypassed")
	}
	stale := command("signal")
	stale.Revision = 0
	before = g.calls
	if _, e = probes.Test(ctx, a, stale); !errors.Is(e, services.ErrConflict) || g.calls != before {
		t.Fatal("Stale settings tested", e)
	}
	throttle := command("signal")
	if _, e = probes.Test(ctx, a, throttle); e == nil {
		t.Fatal("Rapid repeated tests not throttled")
	}
	other := newAdmin()
	pending := command("signal")
	reservation, e := NewIntegrationProbes(db).Reserve(ctx, other, pending, settings.Signature(pending), "fixture-digest", 1000)
	must(e)
	before = g.calls
	result, e = probes.Test(ctx, other, pending)
	must(e)
	if result.State != "pending" || result.ID != reservation.ID || g.calls != before {
		t.Fatal("Pending test replayed")
	}
	forbidden := a
	forbidden.Role = "vendor"
	if _, e = probes.Test(ctx, forbidden, command("signal")); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor test access allowed")
	}
	revoked := newAdmin()
	_, e = db.Exec(`UPDATE users SET active=false WHERE id=$1`, revoked.ID)
	must(e)
	if _, e = probes.Test(ctx, revoked, command("signal")); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Revoked admin tested provider", e)
	}
	after, e := repo.Load(ctx)
	must(e)
	if after.Revision != original.Revision || string(after.SecretCipher) != string(original.SecretCipher) || fmt.Sprint(after.Values) != fmt.Sprint(original.Values) {
		t.Fatal("A test changed saved configuration")
	}
	var persisted string
	must(db.QueryRow(`SELECT coalesce(jsonb_agg(to_jsonb(p))::text,'')FROM integration_settings.probes p`).Scan(&persisted))
	if strings.Contains(persisted, saved) || strings.Contains(persisted, entered) || strings.Contains(persisted, "deployment-only-private") {
		t.Fatal("Probe ledger leaked credential")
	}
	if _, e = db.Exec(`UPDATE integration_settings.probes SET result='{}'WHERE state='passed'`); e == nil {
		t.Fatal("Completed test evidence mutable")
	}
	if _, e = db.Exec(`DELETE FROM integration_settings.probes`); e == nil {
		t.Fatal("Test history deletable")
	}
	report := map[string]any{"unsaved_url_used": true, "unsaved_secret_model_used": true, "blank_retains_saved_secret": true, "explicit_clear_not_sent": true, "override_precedence": true, "tests_never_save_settings": true, "duplicate_and_pending_no_replay": true, "paid_ack_required": true, "geocoding_quota_shared": true, "stale_and_revoked_admin_denied": true, "credentials_not_in_results_or_history": true, "immutable_completed_history": true}
	if path := os.Getenv("DOA_INTEGRATION_PROBE_EVIDENCE"); path != "" {
		raw, _ := json.MarshalIndent(report, "", "  ")
		must(os.WriteFile(path, append(raw, '\n'), 0600))
	}
}
