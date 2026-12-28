package services

import (
	"context"
	qb "gohst/app/integrations/quickbooks"
	"gohst/app/issuance"
	"gohst/app/models"
)

type QuickBooksIssuanceGateway struct{ connection *QuickBooksService }

func NewQuickBooksIssuanceGateway(c *QuickBooksService) *QuickBooksIssuanceGateway {
	return &QuickBooksIssuanceGateway{c}
}
func (g *QuickBooksIssuanceGateway) Current(ctx context.Context, a models.StaffProfile) (issuance.Connection, error) {
	p, e := g.connection.Page(ctx, a, 0)
	c := p.Connection
	return issuance.Connection{Realm: c.Realm, Environment: c.Environment, Company: c.Company, Signature: c.ConfigFingerprint, Ready: e == nil && p.Configured && !p.NeedsReconnect && !c.Deleted && c.Revision > 0}, e
}
func (g *QuickBooksIssuanceGateway) access(ctx context.Context, a models.StaffProfile, expected issuance.Connection) (qb.Connection, string, error) {
	co, e := g.Current(ctx, a)
	if e != nil {
		return qb.Connection{}, "", e
	}
	if !co.Ready || co.Namespace() != expected.Namespace() || co.Signature != expected.Signature {
		return qb.Connection{}, "", ErrConflict
	}
	c := qb.Connection{Realm: co.Realm, Environment: co.Environment, ConfigFingerprint: co.Signature}
	token, e := g.connection.access(ctx, a, c)
	return c, token, e
}
func (g *QuickBooksIssuanceGateway) Verify(ctx context.Context, a models.StaffProfile, b issuance.Batch) (issuance.Check, error) {
	c, t, e := g.access(ctx, a, b.Connection)
	if e != nil {
		return issuance.Check{}, e
	}
	return g.connection.client.VerifyIssuance(ctx, c, t, b.Documents)
}
func (g *QuickBooksIssuanceGateway) Lookup(ctx context.Context, a models.StaffProfile, d issuance.Document, id string) (issuance.Result, error) {
	c, t, e := g.access(ctx, a, d.Connection)
	if e != nil {
		return issuance.Result{}, e
	}
	return g.connection.client.FindIssuance(ctx, c, t, d, id)
}
func (g *QuickBooksIssuanceGateway) Create(ctx context.Context, a models.StaffProfile, d issuance.Document) issuance.Result {
	c, t, e := g.access(ctx, a, d.Connection)
	if e != nil {
		return issuance.Result{State: "blocked", Message: "Authorization/configuration changed before the provider POST. No POST was made."}
	}
	return g.connection.client.CreateIssuance(ctx, c, t, d)
}
