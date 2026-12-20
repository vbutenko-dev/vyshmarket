package main

import (
	"context"
	"log"
	"os"

	"vyshmarket/internal/app"
	"vyshmarket/internal/events"
	"vyshmarket/internal/payments"
	"vyshmarket/internal/web"
)

func main() {
	ctx := context.Background()
	db := app.Database(ctx)
	service, err := payments.New(ctx, db)
	if err != nil {
		log.Fatal(err)
	}
	events.Start(ctx, db, os.Getenv("AMQP_URL"), events.Results, events.Requests, service.Pay)
	web.Serve(service.Handler())
}
