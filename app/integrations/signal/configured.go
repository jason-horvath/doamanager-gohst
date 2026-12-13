package signal

import (
	"context"
	"gohst/app/planner"
	"time"
)

type Settings interface {
	Value(context.Context, string) (string, error)
}
type ConfiguredClient struct{ Settings Settings }

func (c *ConfiguredClient) client(ctx context.Context) (*Client, error) {
	url, e := c.Settings.Value(ctx, "signal_url")
	if e != nil {
		return nil, e
	}
	model, e := c.Settings.Value(ctx, "signal_model")
	if e != nil {
		return nil, e
	}
	return New(url, model), nil
}
func (c *ConfiguredClient) Configured() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	client, e := c.client(ctx)
	return e == nil && client.Configured()
}
func (c *ConfiguredClient) Health(ctx context.Context) bool {
	client, e := c.client(ctx)
	return e == nil && client.Health(ctx)
}
func (c *ConfiguredClient) Rank(ctx context.Context, id int64, rows []planner.RankCandidate) (planner.RankResponse, error) {
	client, e := c.client(ctx)
	if e != nil {
		return planner.RankResponse{}, ErrUnavailable
	}
	return client.Rank(ctx, id, rows)
}
