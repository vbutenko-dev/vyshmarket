package web

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

func Serve(handler http.Handler) {
	server := http.Server{Addr: ":8080", Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func WithUser(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-User-ID"))
		if id == "" || len(id) > 128 || !utf8.ValidString(id) {
			Error(w, http.StatusBadRequest, "Укажите X-User-ID длиной до 128 байт")
			return
		}
		next(w, r, id)
	}
}

func ReadJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || json.Unmarshal(data, dst) != nil {
		Error(w, http.StatusBadRequest, "Проверьте формат JSON и типы полей")
		return false
	}
	return true
}

func JSON(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("write response: %v", err)
	}
}

func Error(w http.ResponseWriter, code int, message string) {
	JSON(w, code, map[string]string{"error": message})
}

func DatabaseError(w http.ResponseWriter, err error) {
	log.Printf("database: %v", err)
	Error(w, http.StatusInternalServerError, "Ошибка при обращении к базе данных")
}
