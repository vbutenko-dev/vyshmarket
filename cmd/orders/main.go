package main

import (
	"context"
	"log"
	"os"

	"vyshmarket/internal/app"
	"vyshmarket/internal/events"
	"vyshmarket/internal/orders"
	"vyshmarket/internal/web"
)

func main() {
	ctx := context.Background()
	db := app.Database(ctx)
	service, err := orders.New(ctx, db)
	if err != nil {
		log.Fatal(err)
	}
	events.Start(ctx, db, os.Getenv("AMQP_URL"), events.Requests, events.Results, service.Finish)
	web.Serve(service.Handler())
}
