package postgres

import (
	"context"
	"errors"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/planner"
)

// A repeatable-read transaction that waited for another command may have an
// older snapshot of its receipt. Re-open the transaction to observe the winner.
func plannerRetryable(e error) bool {
	var pg *pq.Error
	return errors.As(e, &pg) && (pg.Code == "40001" || pg.Code == "40P01" || pg.Code == "23505")
}
func (r *Planner) Enqueue(ctx context.Context, a models.StaffProfile, c int64, input planner.Request) (planner.Run, error) {
	var out planner.Run
	var e error
	for attempt := 0; attempt < 3; attempt++ {
		out, e = r.enqueue(ctx, a, c, input)
		if !plannerRetryable(e) || ctx.Err() != nil {
			return out, e
		}
	}
	return out, e
}
func (r *Planner) Apply(ctx context.Context, a models.StaffProfile, c, id int64, input planner.Command) (planner.Receipt, error) {
	var out planner.Receipt
	var e error
	for attempt := 0; attempt < 3; attempt++ {
		out, e = r.apply(ctx, a, c, id, input)
		if !plannerRetryable(e) || ctx.Err() != nil {
			return out, e
		}
	}
	return out, e
}
