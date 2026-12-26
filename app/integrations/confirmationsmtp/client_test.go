package confirmationsmtp

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"gohst/app/maildelivery"
	"gohst/app/testsupport/smtpfixture"
	"math/big"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestSMTPOutcomeBoundaries(t *testing.T) {
	server, e := smtpfixture.New(nil)
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	port, _ := strconv.Atoi(server.Port())
	c := &Client{Development: true}
	config := maildelivery.Config{Ready: true, Host: "127.0.0.1", Port: port, Security: "loopback"}
	m := maildelivery.Message{From: "sender@example.invalid", To: "recipient@example.invalid", MIME: []byte("From: sender@example.invalid\r\nTo: recipient@example.invalid\r\nSubject: Fixture\r\n\r\nFixture body\r\n")}
	m.Digest = maildelivery.Digest(m.MIME)
	for _, tc := range []struct{ mode, state, stage string }{{"accept", "accepted", "final_acknowledgment"}, {"reject", "failed", "recipient"}, {"drop", "uncertain", "final_acknowledgment"}, {"reject_after_body", "failed", "final_acknowledgment"}, {"quit_drop", "accepted", "final_acknowledgment"}} {
		t.Run(tc.mode, func(t *testing.T) {
			server.Mode(tc.mode)
			out := c.Send(context.Background(), config, m, func(context.Context) error { return nil })
			if out.State != tc.state || out.Stage != tc.stage {
				t.Fatal(out)
			}
		})
	}
	server.Mode("accept")
	before := len(server.Messages())
	out := c.Send(context.Background(), config, m, func(context.Context) error { return errors.New("cancelled before body") })
	if out.State != "blocked" || len(server.Messages()) != before {
		t.Fatal("body was sent without current authorization", out)
	}
	config.Security = "starttls"
	out = c.Send(context.Background(), config, m, func(context.Context) error { return nil })
	if out.State != "failed" || out.Stage != "starttls" {
		t.Fatal("SMTP without TLS upgrade accepted", out)
	}
}

// Trusted local TLS uses ordinary certificate and host verification, never skip-verify.
func TestImplicitTLSCertificatePolicy(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "SMTP fixture"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	server, err := smtpfixture.New(&tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	port, _ := strconv.Atoi(server.Port())
	m := maildelivery.Message{From: "sender@example.invalid", To: "recipient@example.invalid", MIME: []byte("Subject: TLS fixture\r\n\r\nTLS fixture\r\n")}
	m.Digest = maildelivery.Digest(m.MIME)
	cfg := maildelivery.Config{Ready: true, Host: "127.0.0.1", Port: port, Security: "tls"}
	client := &Client{}
	outcome := client.Send(context.Background(), cfg, m, func(context.Context) error { return nil })
	if outcome.State != "failed" || outcome.Stage != "tls" {
		t.Fatal("untrusted certificate accepted", outcome)
	}
	client.roots = x509.NewCertPool()
	client.roots.AddCert(cert)
	outcome = client.Send(context.Background(), cfg, m, func(context.Context) error { return nil })
	if outcome.State != "accepted" {
		t.Fatal("trusted certificate rejected", outcome)
	}
	cfg.Security = "loopback"
	outcome = client.Send(context.Background(), cfg, m, func(context.Context) error { return nil })
	if outcome.Code != "insecure_transport" {
		t.Fatal("production plaintext SMTP allowed", outcome)
	}
}
