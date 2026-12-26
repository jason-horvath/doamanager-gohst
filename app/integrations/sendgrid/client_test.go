package sendgrid

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"gohst/app/maildelivery"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSignedRawEvents(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	pub := base64.StdEncoding.EncodeToString(der)
	now := time.Now()
	at := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`[{"event":"delivered"}]`)
	hash := sha256.Sum256(append([]byte(at), body...))
	sig, _ := ecdsa.SignASN1(rand.Reader, key, hash[:])
	encoded := base64.StdEncoding.EncodeToString(sig)
	if _, e := Verify([]string{"invalid", pub}, at, encoded, body, now); e != nil {
		t.Fatal(e)
	}
	for _, v := range []struct {
		at, sig string
		body    []byte
		now     time.Time
	}{{at, encoded, append(body, ' '), now}, {at, "bad", body, now}, {at, encoded, body, now.Add(26 * time.Hour)}, {at, encoded, body, now.Add(-6 * time.Minute)}} {
		if _, e := Verify([]string{pub}, v.at, v.sig, v.body, v.now); e == nil {
			t.Fatal("Invalid signature/time accepted")
		}
	}
	if _, e := PublicKey(pub); e != nil {
		t.Fatal(e)
	}
}
func TestAPIOutcomeBoundaries(t *testing.T) {
	cfg := maildelivery.Config{Provider: "sendgrid", Ready: true, APIKey: "fixture-secret-not-in-payload", APIBase: "https://api.sendgrid.com", BindKey: "private-binding", From: "sender@example.invalid", GroupID: 7, OpenTracking: true}
	m := maildelivery.Message{From: cfg.From, To: "recipient@example.invalid", MessageID: "<retained@example.invalid>", Text: "Frozen content", HTML: "<p>Frozen content</p>", Subject: "Frozen subject", MIME: []byte("retained MIME")}
	m.Digest = maildelivery.Digest(m.MIME)
	if e := maildelivery.FreezeSendGrid(&m, cfg); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(m.ProviderRequest), cfg.APIKey) || len(m.Correlation) != 64 {
		t.Fatal("Invalid private correlation/payload")
	}
	var request map[string]json.RawMessage
	json.Unmarshal(m.ProviderRequest, &request)
	if !strings.Contains(string(request["tracking_settings"]), `"open_tracking":{"enable":true}`) || !strings.Contains(string(request["asm"]), `7`) {
		t.Fatal("Saved tracking/subscription configuration missing")
	}
	for _, code := range []int{202, 429, 400, 401, 403, 500, 302, 0} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			var calls atomic.Int32
			var checks atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				raw, _ := io.ReadAll(r.Body)
				if string(raw) != string(m.ProviderRequest) || r.Header.Get("Authorization") != "Bearer "+cfg.APIKey || r.URL.Path != "/v3/mail/send" {
					t.Error("Provider request changed")
				}
				if code == 0 {
					conn, _, _ := w.(http.Hijacker).Hijack()
					conn.Close()
					return
				}
				if code == 429 {
					w.Header().Set("Retry-After", "7200")
				}
				w.Header().Set("X-Message-Id", "fixture-id")
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(code)
			}))
			defer server.Close()
			c := Client{BaseURL: server.URL, Fixture: true}
			o := c.Send(context.Background(), cfg, m, func(context.Context) error { checks.Add(1); return nil })
			expected := "failed"
			if code == 202 {
				expected = "accepted"
			}
			if code == 401 || code == 403 {
				expected = "blocked"
			}
			if code == 0 || code >= 500 {
				expected = "uncertain"
			}
			if o.State != expected || calls.Load() != 1 || checks.Load() != 1 {
				t.Fatal("Incorrect boundary", o, calls.Load(), checks.Load())
			}
			if maildelivery.TemporaryNonAcceptance(o) != (code == 429) {
				t.Fatal("Unsafe retry classification", o)
			}
			if code == 429 && o.RetryNotBefore.Before(time.Now().Add(119*time.Minute)) {
				t.Fatal("Provider Retry-After ignored")
			}
			if code == 202 && o.ProviderID != "fixture-id" {
				t.Fatal("Provider acknowledgment not retained")
			}
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			t.Error("Disallowed body transferred")
		}
	}))
	defer server.Close()
	c := Client{BaseURL: server.URL, Fixture: true}
	if o := c.Send(context.Background(), cfg, m, func(context.Context) error { return errors.New("authority revoked") }); o.State != "blocked" {
		t.Fatal(o)
	}
	altered := m
	altered.ProviderRequest = append(append([]byte{}, m.ProviderRequest...), ' ')
	if o := c.Send(context.Background(), cfg, altered, func(context.Context) error { t.Fatal("Tampered request reached preflight"); return nil }); o.State != "blocked" {
		t.Fatal(o)
	}
	if _, e := (&Client{BaseURL: "http://example.com", Fixture: true}).endpoint(cfg); e == nil {
		t.Fatal("External fixture override permitted")
	}
}
func TestSandboxProbe(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var v struct {
			Mail struct {
				Sandbox struct {
					Enable bool `json:"enable"`
				} `json:"sandbox_mode"`
			} `json:"mail_settings"`
		}
		json.NewDecoder(r.Body).Decode(&v)
		if !v.Mail.Sandbox.Enable {
			t.Error("Probe could deliver mail")
		}
		w.WriteHeader(200)
	}))
	defer s.Close()
	c := Client{BaseURL: s.URL, Fixture: true}
	r, e := c.Probe(context.Background(), maildelivery.Config{From: "sender@example.invalid", APIKey: "fixture"})
	if e != nil || !r.Passed || calls.Load() != 1 {
		t.Fatal(r, e, calls.Load())
	}
}
