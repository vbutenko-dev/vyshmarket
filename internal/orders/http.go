package orders

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"vyshmarket/internal/web"
)

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /orders", web.WithUser(s.create))
	mux.HandleFunc("GET /orders", web.WithUser(s.list))
	mux.HandleFunc("GET /orders/{id}", web.WithUser(s.get))
	return mux
}

func (s *Service) create(w http.ResponseWriter, r *http.Request, user string) {
	var input struct {
		Amount      int64  `json:"amount"`
		Description string `json:"description"`
	}
	if !web.ReadJSON(w, r, &input) {
		return
	}
	o := order{UserID: user, Amount: input.Amount, Description: strings.TrimSpace(input.Description)}
	if o.Amount <= 0 || o.Description == "" || strings.ContainsRune(o.Description, 0) {
		web.Error(w, http.StatusBadRequest, "Укажите положительную сумму и описание заказа")
		return
	}
	if err := s.save(r.Context(), &o); err != nil {
		web.DatabaseError(w, err)
		return
	}
	w.Header().Set("Location", "/orders/"+o.ID)
	web.JSON(w, http.StatusCreated, o)
}

const userOrders = `
        SELECT id, user_id, amount, description, status FROM orders
        WHERE user_id = $1`

func (s *Service) list(w http.ResponseWriter, r *http.Request, user string) {
	rows, err := s.db.Query(r.Context(), userOrders+" ORDER BY created_at DESC, id", user)
	if err != nil {
		web.DatabaseError(w, err)
		return
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[order])
	if err != nil {
		web.DatabaseError(w, err)
		return
	}
	web.JSON(w, http.StatusOK, result)
}

func (s *Service) get(w http.ResponseWriter, r *http.Request, user string) {
	id := r.PathValue("id")
	if !utf8.ValidString(id) || strings.ContainsRune(id, 0) {
		web.Error(w, http.StatusBadRequest, "Некорректный ID заказа")
		return
	}
	var o order
	err := s.db.QueryRow(r.Context(), userOrders+" AND id = $2", user, id).
		Scan(&o.ID, &o.UserID, &o.Amount, &o.Description, &o.Status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		web.Error(w, http.StatusNotFound, "Заказ не найден")
	case err != nil:
		web.DatabaseError(w, err)
	default:
		web.JSON(w, http.StatusOK, o)
	}
}
