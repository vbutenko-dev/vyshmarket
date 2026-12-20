package main

import (
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"

	"vyshmarket/internal/web"
)

func proxy(key string) http.Handler {
	target, err := url.Parse(os.Getenv(key))
	if err != nil || target.Scheme != "http" || target.Host == "" {
		log.Fatalf("invalid %s", key)
	}
	return &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
	}}
}

func main() {
	mux := http.NewServeMux()
	orders, payments := proxy("ORDERS_URL"), proxy("PAYMENTS_URL")
	mux.Handle("/orders", orders)
	mux.Handle("/orders/", orders)
	mux.Handle("/accounts", payments)
	mux.Handle("/accounts/", payments)

	web.Serve(mux)
}
