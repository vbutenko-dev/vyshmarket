package payments

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"vyshmarket/internal/web"
)

type account struct {
	UserID  string `json:"user_id"`
	Balance int64  `json:"balance"`
}

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /accounts", web.WithUser(s.create))
	mux.HandleFunc("POST /accounts/top-up", web.WithUser(s.topUp))
	mux.HandleFunc("GET /accounts/balance", web.WithUser(s.balance))
	return mux
}

func (s *Service) create(w http.ResponseWriter, r *http.Request, user string) {
	tag, err := s.db.Exec(r.Context(), "INSERT INTO accounts (user_id) VALUES ($1) ON CONFLICT DO NOTHING", user)
	switch {
	case err != nil:
		web.DatabaseError(w, err)
	case tag.RowsAffected() == 0:
		web.Error(w, http.StatusConflict, "Счёт уже открыт")
	default:
		web.JSON(w, http.StatusCreated, account{UserID: user})
	}
}

func (s *Service) topUp(w http.ResponseWriter, r *http.Request, user string) {
	var input struct {
		Amount int64 `json:"amount"`
	}
	if !web.ReadJSON(w, r, &input) {
		return
	}
	if input.Amount <= 0 {
		web.Error(w, http.StatusBadRequest, "Сумма пополнения должна быть положительной")
		return
	}
	row := s.db.QueryRow(r.Context(), `
        UPDATE accounts SET balance = balance + $2
        WHERE user_id = $1 RETURNING balance`, user, input.Amount)
	writeBalance(w, user, row)
}

func (s *Service) balance(w http.ResponseWriter, r *http.Request, user string) {
	row := s.db.QueryRow(r.Context(), "SELECT balance FROM accounts WHERE user_id = $1", user)
	writeBalance(w, user, row)
}

func writeBalance(w http.ResponseWriter, user string, row pgx.Row) {
	a := account{UserID: user}
	err := row.Scan(&a.Balance)
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "22003" {
		web.Error(w, http.StatusBadRequest, "Сумма превышает допустимый баланс")
		return
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		web.Error(w, http.StatusNotFound, "Счёт не найден")
	case err != nil:
		web.DatabaseError(w, err)
	default:
		web.JSON(w, http.StatusOK, a)
	}
}
