package sendgrid

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"strconv"
	"time"
)

func PublicKey(value string) (*ecdsa.PublicKey, error) {
	raw, e := base64.StdEncoding.DecodeString(value)
	if e != nil {
		return nil, e
	}
	v, e := x509.ParsePKIXPublicKey(raw)
	if e != nil {
		return nil, e
	}
	key, ok := v.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("Expected a P-256 public key")
	}
	return key, nil
}
func Verify(keys []string, timestamp, signature string, body []byte, now time.Time) (string, error) {
	seconds, e := strconv.ParseInt(timestamp, 10, 64)
	if e != nil {
		return "", e
	}
	at := time.Unix(seconds, 0)
	if at.After(now.Add(5*time.Minute)) || at.Before(now.Add(-25*time.Hour)) {
		return "", errors.New("Webhook timestamp outside retry window")
	}
	sig, e := base64.StdEncoding.DecodeString(signature)
	if e != nil {
		return "", e
	}
	h := sha256.New()
	h.Write([]byte(timestamp))
	h.Write(body)
	digest := h.Sum(nil)
	for _, s := range keys {
		key, e := PublicKey(s)
		if e == nil && ecdsa.VerifyASN1(key, digest, sig) {
			keyHash := sha256.Sum256([]byte(s))
			return base64.RawURLEncoding.EncodeToString(keyHash[:]), nil
		}
	}
	return "", errors.New("Unverified SendGrid signature")
}
