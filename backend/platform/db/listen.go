package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Listener receives one channel's NOTIFY payloads. OnListen runs each time LISTEN is (re)established, before any
// payload from that connection: notices sent while no connection listened are lost, so the caller forgets what it
// derived from them. OnNotify runs for every payload, in order, on one goroutine.
type Listener struct {
	Channel  string
	OnListen func()
	OnNotify func(payload string)
	Log      *slog.Logger
}

const (
	listenRetryMin = time.Second
	listenRetryMax = 30 * time.Second
)

// Listen holds one connection of the bound pool LISTENing on l.Channel until ctx is cancelled (then it returns
// nil), reconnecting with backoff after any error. The connection is taken out of the pool for good (Hijack), so a
// connection that LISTENs is never handed to a request. LISTEN needs no privilege and reads no table.
func (t Tenants) Listen(ctx context.Context, l Listener) error {
	return listen(ctx, t.pool, l)
}

// ListenPool is Listen on any pool (platformdb.Listen: the platform pool, for ingest).
func ListenPool(ctx context.Context, pool *pgxpool.Pool, l Listener) error {
	return listen(ctx, pool, l)
}

func listen(ctx context.Context, pool *pgxpool.Pool, l Listener) error {
	wait := listenRetryMin
	for {
		heard, err := listenOnce(ctx, pool, l)
		if ctx.Err() != nil {
			return nil
		}
		if heard {
			wait = listenRetryMin
		}
		l.Log.WarnContext(ctx, "db: listen connection lost; retrying", slog.String("channel", l.Channel),
			slog.Duration("in", wait), slog.Any("error", err))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		wait = min(wait*2, listenRetryMax)
	}
}

// listenOnce runs one connection; established reports whether LISTEN succeeded on it (the backoff restarts then).
func listenOnce(ctx context.Context, pool *pgxpool.Pool, l Listener) (established bool, err error) {
	pc, err := pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("acquire: %w", err)
	}
	conn := pc.Hijack()
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = conn.Close(cctx)
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{l.Channel}.Sanitize()); err != nil {
		return false, fmt.Errorf("listen: %w", err)
	}
	l.Log.InfoContext(ctx, "db: listening", slog.String("channel", l.Channel))
	if l.OnListen != nil {
		l.OnListen()
	}
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return true, nil
			}
			return true, fmt.Errorf("wait: %w", err)
		}
		if n.Channel == l.Channel {
			l.OnNotify(n.Payload)
		}
	}
}
