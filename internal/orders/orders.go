package orders

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"vyshmarket/internal/events"
)

type order struct {
	ID          string `json:"id"`
	UserID      string `json:"user_id"`
	Amount      int64  `json:"amount"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

type Service struct {
	db *pgxpool.Pool
}

func New(ctx context.Context, db *pgxpool.Pool) (*Service, error) {
	_, err := db.Exec(ctx, events.OutboxSchema+`
        CREATE TABLE IF NOT EXISTS orders (
            id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
            user_id text NOT NULL,
            amount bigint NOT NULL CHECK (amount > 0),
            description text NOT NULL,
            status text NOT NULL DEFAULT 'NEW' CHECK (status IN ('NEW','FINISHED','CANCELLED')),
            created_at timestamptz NOT NULL DEFAULT now()
        );
        CREATE INDEX IF NOT EXISTS user_orders ON orders (user_id, created_at DESC)`)
	if err != nil {
		return nil, err
	}
	return &Service{db: db}, nil
}

func (s *Service) save(ctx context.Context, o *order) error {
	// В одной транзакции сохраняем заказ и задание на оплату в Outbox.
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
            INSERT INTO orders (user_id, amount, description) VALUES ($1, $2, $3)
            RETURNING id, status`, o.UserID, o.Amount, o.Description).Scan(&o.ID, &o.Status)
		if err != nil {
			return err
		}
		payment := events.Payment{OrderID: o.ID, UserID: o.UserID, Amount: o.Amount}
		return events.Save(ctx, tx, o.ID, payment)
	})
}

func (s *Service) Finish(ctx context.Context, body []byte) error {
	var result events.Result
	if json.Unmarshal(body, &result) != nil || strings.TrimSpace(result.OrderID) == "" ||
		(result.Status != events.Finished && result.Status != events.Cancelled) {
		return events.ErrInvalid
	}
	// Меняем только NEW, чтобы повторный ответ не перезаписал итог заказа.
	_, err := s.db.Exec(ctx, "UPDATE orders SET status = $2 WHERE id = $1 AND status = 'NEW'", result.OrderID, result.Status)
	return err
}
