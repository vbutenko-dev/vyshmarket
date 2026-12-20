package payments_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"vyshmarket/internal/payments"
	"vyshmarket/internal/testdb"
)

func setup(t *testing.T) (*payments.Service, *pgxpool.Pool) {
	t.Helper()
	db := testdb.New(t)
	s, err := payments.New(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	return s, db
}

func account(t *testing.T, h http.Handler, method, path, body string, status int) int64 {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Header.Set("X-User-ID", "alice")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Errorf("%s %s: got %d %s, want %d", method, path, rec.Code, rec.Body, status)
	}
	var reply struct {
		Balance int64 `json:"balance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Error(err)
	}
	return reply.Balance
}

func openAccount(t *testing.T, s *payments.Service, amount int64) http.Handler {
	t.Helper()
	h := s.Handler()
	account(t, h, "POST", "/accounts", "", 201)
	account(t, h, "POST", "/accounts/top-up", fmt.Sprintf(`{"amount":%d}`, amount), 200)
	return h
}

func checkBalance(t *testing.T, h http.Handler, want int64) {
	t.Helper()
	if got := account(t, h, "GET", "/accounts/balance", "", 200); got != want {
		t.Fatalf("balance = %d, want %d", got, want)
	}
}

func pay(t *testing.T, s *payments.Service, id string, amount int64) {
	t.Helper()
	msg := fmt.Sprintf(`{"order_id":%q,"user_id":"alice","amount":%d}`, id, amount)
	if err := s.Pay(t.Context(), []byte(msg)); err != nil {
		t.Errorf("pay %s: %v", id, err)
	}
}

func checkResults(t *testing.T, db *pgxpool.Pool, wantFinished, wantCancelled int) {
	t.Helper()
	var finished, cancelled, total int
	err := db.QueryRow(t.Context(), `
		SELECT count(*) FILTER (WHERE payload->>'status' = 'FINISHED' AND payload->>'order_id' = order_id),
		       count(*) FILTER (WHERE payload->>'status' = 'CANCELLED' AND payload->>'order_id' = order_id),
		       count(*) FROM outbox`).Scan(&finished, &cancelled, &total)
	if err != nil {
		t.Fatal(err)
	}
	if finished != wantFinished || cancelled != wantCancelled || total != wantFinished+wantCancelled {
		t.Errorf("outbox: %d finished, %d cancelled, %d total, want %d finished and %d cancelled",
			finished, cancelled, total, wantFinished, wantCancelled)
	}
}

func TestInvalidTopUp(t *testing.T) {
	h := new(payments.Service).Handler()
	for _, body := range []string{`{"amount":-1}`, `{"amount":0}`, `{"amount":1.5}`, `{}`} {
		account(t, h, "POST", "/accounts/top-up", body, 400)
	}
}

func TestConcurrentDuplicates(t *testing.T) {
	s, db := setup(t)
	h := openAccount(t, s, 100000)

	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() { pay(t, s, "same", 30000) })
	}
	wg.Wait()
	checkResults(t, db, 1, 0)
	checkBalance(t, h, 70000)
}

func TestConcurrentTopUpsAndPayments(t *testing.T) {
	s, db := setup(t)
	h := openAccount(t, s, 1200)

	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() { pay(t, s, fmt.Sprintf("order-%d", i), 100) })
		wg.Go(func() { account(t, h, "POST", "/accounts/top-up", `{"amount":50}`, 200) })
	}
	wg.Wait()
	checkResults(t, db, 12, 0)
	checkBalance(t, h, 600)
}

func TestCompetingPayments(t *testing.T) {
	s, db := setup(t)
	h := openAccount(t, s, 100)

	var wg sync.WaitGroup
	for _, id := range []string{"a", "b"} {
		wg.Go(func() { pay(t, s, id, 70) })
	}
	wg.Wait()
	checkResults(t, db, 1, 1)
	checkBalance(t, h, 30)
}

func TestResultFailureRollsBackPayment(t *testing.T) {
	s, db := setup(t)
	h := openAccount(t, s, 500)
	testdb.Exec(t, db, "ALTER TABLE outbox ADD CONSTRAINT unavailable CHECK (false)")
	msg := []byte(`{"user_id":"alice","amount":300,"order_id":"retry"}`)
	if err := s.Pay(t.Context(), msg); err == nil {
		t.Fatal("expected outbox insert failure")
	}
	checkBalance(t, h, 500)

	testdb.Exec(t, db, "ALTER TABLE outbox DROP CONSTRAINT unavailable")
	if err := s.Pay(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	checkResults(t, db, 1, 0)
	checkBalance(t, h, 200)
}

func TestDeclineIsFinal(t *testing.T) {
	for _, tc := range []struct {
		name       string
		hasAccount bool
	}{
		{"missing account", false},
		{"insufficient funds", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := setup(t)
			h := s.Handler()
			if tc.hasAccount {
				account(t, h, "POST", "/accounts", "", 201)
			}
			pay(t, s, "declined", 300)
			checkResults(t, db, 0, 1)
			testdb.Exec(t, db, "DELETE FROM outbox WHERE order_id = 'declined'")
			if !tc.hasAccount {
				account(t, h, "POST", "/accounts", "", 201)
			}
			account(t, h, "POST", "/accounts/top-up", `{"amount":500}`, 200)
			pay(t, s, "declined", 300)
			checkResults(t, db, 0, 0)
			checkBalance(t, h, 500)
		})
	}
}
