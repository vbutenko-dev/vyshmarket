package orders_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"vyshmarket/internal/events"
	"vyshmarket/internal/orders"
	"vyshmarket/internal/testdb"
)

func request(t *testing.T, h http.Handler, user, method, path, body string, status int) []byte {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	r.Header.Set("X-User-ID", user)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body, status)
	}
	return w.Body.Bytes()
}

func TestInvalidOrder(t *testing.T) {
	h := new(orders.Service).Handler()
	for _, tc := range []struct {
		name, user, body string
	}{
		{"missing user", "", `{"amount":1,"description":"book"}`},
		{"zero", "alice", `{"amount":0,"description":"book"}`},
		{"fraction", "alice", `{"amount":0.5,"description":"book"}`},
		{"blank", "alice", `{"amount":1,"description":"  "}`},
		{"nul", "alice", `{"amount":1,"description":"a\u0000b"}`},
		{"extra object", "alice", `{"amount":1,"description":"book"}{}`},
	} {
		t.Run(tc.name, func(t *testing.T) { request(t, h, tc.user, "POST", "/orders", tc.body, 400) })
	}
}

func TestOrderAndPaymentEvent(t *testing.T) {
	db := testdb.New(t)
	ctx := t.Context()
	s, err := orders.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	body := `{"amount":30000,"description":"Блокнот"}`
	testdb.Exec(t, db, "ALTER TABLE outbox ADD CONSTRAINT unavailable CHECK (false)")
	request(t, h, "alice", "POST", "/orders", body, 500)
	if got := request(t, h, "alice", "GET", "/orders", "", 200); strings.TrimSpace(string(got)) != "[]" {
		t.Fatalf("orphaned order: %s", got)
	}
	testdb.Exec(t, db, "ALTER TABLE outbox DROP CONSTRAINT unavailable")

	var o struct{ ID, Status string }
	raw := request(t, h, "alice", "POST", "/orders", body, 201)
	if err := json.Unmarshal(raw, &o); err != nil || o.ID == "" || o.Status != "NEW" {
		t.Fatalf("create: %s, %v", raw, err)
	}
	var p events.Payment
	err = db.QueryRow(ctx, "SELECT payload FROM outbox WHERE order_id = $1", o.ID).Scan(&p)
	if err != nil || p.OrderID != o.ID || p.Amount != 30000 || p.UserID != "alice" {
		t.Fatalf("payment: %+v, %v", p, err)
	}
	for _, status := range []string{"FINISHED", "FINISHED", "CANCELLED"} {
		event, err := json.Marshal(events.Result{OrderID: o.ID, Status: status})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Finish(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	path := "/orders/" + o.ID
	request(t, h, "bob", "GET", path, "", 404)
	raw = request(t, h, "alice", "GET", path, "", 200)
	if err := json.Unmarshal(raw, &o); err != nil || o.Status != "FINISHED" {
		t.Fatalf("final: %s, %v", raw, err)
	}
}
