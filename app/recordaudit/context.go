package recordaudit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"gohst/app/models"
	"sync"
)

type Identity struct {
	AccountID   int64
	CampaignID  int64
	AuthVersion int64
	Kind        string
	Component   string
	RequestedBy int64
	RequestID   string
	Operation   string
}
type contextKey struct{}
type requestKey struct{}
type Trace struct {
	mu       sync.Mutex
	Identity Identity
}

func NewRequest(ctx context.Context, requestID string) (context.Context, *Trace) {
	if requestID == "" {
		var b [16]byte
		_, _ = rand.Read(b[:])
		requestID = hex.EncodeToString(b[:])
	}
	t := &Trace{Identity: Identity{Kind: "anonymous", RequestID: requestID}}
	return context.WithValue(ctx, requestKey{}, t), t
}
func (t *Trace) Read() Identity { t.mu.Lock(); defer t.mu.Unlock(); return t.Identity }
func BindAuthenticated(ctx context.Context, p models.StaffProfile) {
	if t, ok := ctx.Value(requestKey{}).(*Trace); ok {
		t.mu.Lock()
		t.Identity.AccountID = p.ID
		t.Identity.AuthVersion = p.AuthVersion
		t.Identity.Kind = "user"
		t.mu.Unlock()
	}
}
func FromContext(ctx context.Context) Identity {
	if v, ok := ctx.Value(contextKey{}).(Identity); ok {
		return v
	}
	if t, ok := ctx.Value(requestKey{}).(*Trace); ok {
		return t.Read()
	}
	return Identity{Kind: "unattributed"}
}
func WithAccount(ctx context.Context, p models.StaffProfile) context.Context {
	v := FromContext(ctx)
	v.AccountID = p.ID
	v.AuthVersion = p.AuthVersion
	v.Kind = "user"
	return context.WithValue(ctx, contextKey{}, v)
}
func WithSystem(ctx context.Context, component string, requestedBy int64) context.Context {
	v := FromContext(ctx)
	v.AccountID = 0
	v.AuthVersion = 0
	v.Kind = "system"
	v.Component = component
	v.RequestedBy = requestedBy
	return context.WithValue(ctx, contextKey{}, v)
}

func BindCampaign(ctx context.Context, id int64) {
	if t, ok := ctx.Value(requestKey{}).(*Trace); ok {
		t.mu.Lock()
		t.Identity.CampaignID = id
		t.mu.Unlock()
	}
}
