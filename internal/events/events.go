package events

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const (
	Requests  = "payment.requests"
	Results   = "payment.results"
	Finished  = "FINISHED"
	Cancelled = "CANCELLED"
)

var ErrInvalid = errors.New("invalid payment event")

type Payment struct {
	OrderID string `json:"order_id"`
	UserID  string `json:"user_id"`
	Amount  int64  `json:"amount"`
}

type Result struct {
	OrderID string `json:"order_id"`
	Status  string `json:"status"`
}

const OutboxSchema = `
        CREATE TABLE IF NOT EXISTS outbox (
            order_id text PRIMARY KEY,
            seq bigint GENERATED ALWAYS AS IDENTITY,
            payload jsonb NOT NULL
        );
        CREATE INDEX IF NOT EXISTS outbox_seq ON outbox (seq);`

func Save(ctx context.Context, tx pgx.Tx, orderID string, payload any) error {
	_, err := tx.Exec(ctx, "INSERT INTO outbox (order_id, payload) VALUES ($1, $2)", orderID, payload)
	return err
}
