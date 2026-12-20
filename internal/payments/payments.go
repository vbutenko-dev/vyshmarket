package payments

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"vyshmarket/internal/events"
)

type Service struct {
	db *pgxpool.Pool
}

func New(ctx context.Context, db *pgxpool.Pool) (*Service, error) {
	_, err := db.Exec(ctx, events.OutboxSchema+`
        CREATE TABLE IF NOT EXISTS accounts (
            user_id text PRIMARY KEY,
            balance bigint NOT NULL DEFAULT 0 CHECK (balance >= 0)
        );
        CREATE TABLE IF NOT EXISTS inbox (
            order_id text PRIMARY KEY,
            user_id text NOT NULL,
            amount bigint NOT NULL CHECK (amount > 0)
        )`)
	if err != nil {
		return nil, err
	}
	return &Service{db: db}, nil
}

func (s *Service) Pay(ctx context.Context, body []byte) error {
	var p events.Payment
	if json.Unmarshal(body, &p) != nil || strings.TrimSpace(p.OrderID) == "" ||
		strings.TrimSpace(p.UserID) == "" || p.Amount <= 0 {
		return events.ErrInvalid
	}

	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Уникальный order_id в Inbox защищает от повторного списания.
		saved, err := tx.Exec(ctx, `
            INSERT INTO inbox (order_id, user_id, amount) VALUES ($1, $2, $3)
            ON CONFLICT (order_id) DO NOTHING`, p.OrderID, p.UserID, p.Amount)
		if err != nil || saved.RowsAffected() == 0 {
			return err
		}

		// Один UPDATE защищает от перерасхода при одновременной оплате двух заказов.
		debit, err := tx.Exec(ctx, `
            UPDATE accounts SET balance = balance - $2
            WHERE user_id = $1 AND balance >= $2`, p.UserID, p.Amount)
		if err != nil {
			return err
		}
		result := events.Result{OrderID: p.OrderID, Status: events.Cancelled}
		if debit.RowsAffected() == 1 {
			result.Status = events.Finished
		}
		// При ошибке записи в Outbox откатятся и списание, и запись в Inbox.
		return events.Save(ctx, tx, p.OrderID, result)
	})
}
