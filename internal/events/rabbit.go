package events

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
)

func Start(ctx context.Context, db *pgxpool.Pool, url, outgoing, incoming string, handle func(context.Context, []byte) error) {
	go reconnect(ctx, url, outgoing, func(ch *amqp.Channel) error {
		return publish(ctx, ch, db, outgoing)
	})
	go reconnect(ctx, url, incoming, func(ch *amqp.Channel) error {
		return consume(ctx, ch, incoming, handle)
	})
}

func reconnect(ctx context.Context, url, queue string, run func(*amqp.Channel) error) {
	for ctx.Err() == nil {
		err := session(url, queue, run)
		if ctx.Err() != nil {
			return
		}
		log.Printf("%s: %v, reconnecting", queue, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func session(url, queue string, run func(*amqp.Channel) error) error {
	conn, err := amqp.Dial(url)
	if err != nil {
		return err
	}
	defer conn.Close()
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	if _, err = ch.QueueDeclare(queue, true, false, false, false, nil); err != nil {
		return err
	}
	return run(ch)
}

func publish(ctx context.Context, ch *amqp.Channel, db *pgxpool.Pool, queue string) error {
	if err := ch.Confirm(false); err != nil {
		return err
	}
	returns := ch.NotifyReturn(make(chan amqp.Return, 1))
	closed := ch.NotifyClose(make(chan *amqp.Error, 1))
	for {
		msg := amqp.Publishing{ContentType: "application/json", DeliveryMode: amqp.Persistent}
		err := db.QueryRow(ctx, "SELECT order_id, payload FROM outbox ORDER BY seq LIMIT 1").
			Scan(&msg.MessageId, &msg.Body)
		if errors.Is(err, pgx.ErrNoRows) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-closed:
				return amqp.ErrClosed
			case <-time.After(100 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return err
		}

		if err := send(ctx, ch, queue, returns, msg); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "DELETE FROM outbox WHERE order_id = $1", msg.MessageId); err != nil {
			return err
		}
	}
}

func send(ctx context.Context, ch *amqp.Channel, queue string, returns <-chan amqp.Return, msg amqp.Publishing) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	confirm, err := ch.PublishWithDeferredConfirmWithContext(ctx, "", queue, true, false, msg)
	if err != nil {
		return err
	}
	ack, err := confirm.WaitContext(ctx)
	if err != nil {
		return err
	}
	if !ack {
		return errors.New("broker did not confirm the message")
	}
	// Если очереди нет, RabbitMQ возвращает сообщение до подтверждения публикации.
	select {
	case returned := <-returns:
		return fmt.Errorf("message returned: %s", returned.ReplyText)
	default:
		return nil
	}
}

func consume(ctx context.Context, ch *amqp.Channel, queue string, handle func(context.Context, []byte) error) error {
	if err := ch.Qos(1, 0, false); err != nil {
		return err
	}
	messages, err := ch.ConsumeWithContext(ctx, queue, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	for msg := range messages {
		err := handle(ctx, msg.Body)
		switch {
		case errors.Is(err, ErrInvalid):
			log.Printf("%s: rejecting malformed event", queue)
			err = msg.Reject(false)
		case err == nil:
			// Подтверждаем после транзакции. При сбое до Ack брокер доставит сообщение повторно.
			err = msg.Ack(false)
		}
		if err != nil {
			return err
		}
	}
	return amqp.ErrClosed
}
