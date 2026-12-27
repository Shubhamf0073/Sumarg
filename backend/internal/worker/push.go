package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

const (
	pushBatch       = 20
	pushMaxAttempts = 4
	// pushLease holds a claimed row for this worker longer than a whole round (parallel rows, each sending to a
	// few tokens within fcmTimeout).
	pushLease = 3 * time.Minute
	// PushPoll is how often the outbox is checked for pushes.
	PushPoll = 2 * time.Second
	// pushAuthDelay: a row held back by ErrPushAuth is tried again after this, without counting a try.
	pushAuthDelay = 2 * time.Minute
	// FCM's message limit is 4 KB; a school's long cancel reason must not make FCM call the payload (and so the
	// tokens) invalid.
	pushTitleMax = 200
	pushBodyMax  = 1000
)

// clip cuts s to at most n runes, ending in "…" when cut.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// pushRetryDelay after the nth failed send (n = attempts so far, from 0): 30 s → 2 min → 10 min, then the 4th try
// is the last.
func pushRetryDelay(n int16) time.Duration {
	return []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute}[min(max(n, 0), 2)]
}

// PushWorker sends the queued 'push' rows (M4.4, docs/05 §6): to every live token of the recipient (a guardian's
// parent-app sessions, a staff user's app sessions), in the guardian's language. A row with no live token is
// skipped (the SMS fallback has no DLT template for these events yet); a dead token is marked invalid.
type PushWorker struct {
	DB    InPlatform
	Push  PushSender
	Log   *slog.Logger
	Clock clock.Clock
	Poll  time.Duration
}

// Run polls until ctx ends; a failed round (database down) is logged and tried again on the next tick.
func (w PushWorker) Run(ctx context.Context) error {
	poll := w.Poll
	if poll <= 0 {
		poll = PushPoll
	}
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		if err := w.Drain(ctx); err != nil && ctx.Err() == nil {
			w.Log.ErrorContext(ctx, "push round failed", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Drain settles every due row, a batch at a time.
func (w PushWorker) Drain(ctx context.Context) error {
	for {
		n, err := w.round(ctx)
		if err != nil || n < pushBatch {
			return err
		}
	}
}

// round claims a batch in a short transaction, then sends with no transaction open and settles each row in its own.
func (w PushWorker) round(ctx context.Context) (int, error) {
	var rows []platformq.ClaimPushRow
	err := w.DB(ctx, func(tx pgx.Tx) error {
		var err error
		rows, err = platformq.New(tx).ClaimPush(ctx, pushLease.Seconds(), pushBatch)
		return err
	})
	if err != nil {
		return 0, err
	}
	errs := make([]error, len(rows))
	var wg sync.WaitGroup
	for i, r := range rows {
		wg.Go(func() { errs[i] = w.settle(ctx, r) })
	}
	wg.Wait()
	return len(rows), errors.Join(errs...)
}

// settle decides one claimed row: skip, send, retry or fail.
func (w PushWorker) settle(ctx context.Context, r platformq.ClaimPushRow) error {
	done := func(status string, reason *string) error {
		return w.DB(ctx, func(tx pgx.Tx) error {
			return oneRow(platformq.New(tx).SettlePush(ctx, status, reason, r.TenantID, r.ID))
		})
	}
	skip := func(reason string) error { return done("skipped", &reason) }
	if !r.RecipientOk {
		switch {
		case r.GuardianID != nil:
			return skip("guardian app disabled")
		case r.StudentID != nil:
			return skip("student app disabled")
		}
		return skip("user inactive")
	}
	var tokens []platformq.LivePushTokensRow
	err := w.DB(ctx, func(tx pgx.Tx) error {
		var err error
		tokens, err = platformq.New(tx).LivePushTokens(ctx, r.TenantID, r.GuardianID, r.StudentID, r.UserID)
		return err
	})
	if err != nil {
		return err
	}
	if len(tokens) == 0 {
		return skip(noTokenReason(r))
	}
	title, body := RenderPush(r.Event, r.Language, r.Title, r.Body, r.Data, r.CreatedAt, w.Clock.Now())
	title, body = clip(title, pushTitleMax), clip(body, pushBodyMax)
	channel, urgent := pushChannel(r.Event)
	data := pushData(r.Event, r.ID, r.Data)
	sent := 0
	var lastErr error
	for _, tk := range tokens {
		sctx, cancel := context.WithTimeout(ctx, fcmTimeout)
		err := w.Push.Send(sctx, PushMessage{Token: tk.FcmToken, Platform: tk.Platform, Title: title, Body: body,
			Data: data, Channel: channel, Urgent: urgent})
		cancel()
		switch {
		case err == nil:
			sent++
		case errors.Is(err, ErrTokenInvalid):
			if err := w.DB(ctx, func(tx pgx.Tx) error {
				_, err := platformq.New(tx).InvalidatePushToken(ctx, r.TenantID, tk.ID)
				return err
			}); err != nil {
				return err
			}
			w.Log.InfoContext(ctx, "push token invalid", slog.Int64("tenant_id", r.TenantID),
				slog.Int64("push_token_id", tk.ID), slog.String("error", err.Error()))
		default:
			lastErr = err
		}
	}
	switch {
	case sent > 0: // a device has it; one that failed for now isn't sent a second copy later
		return done("sent", nil)
	case lastErr == nil: // every token was dead
		return skip(noTokenReason(r))
	}
	msg := lastErr.Error()
	if errors.Is(lastErr, ErrPushAuth) {
		w.Log.ErrorContext(ctx, "push sender not authorised (check FCM_PROJECT_ID and the service account)",
			slog.Int64("tenant_id", r.TenantID), slog.Int64("notification_id", r.ID), slog.String("error", msg))
		return w.DB(ctx, func(tx pgx.Tx) error {
			return oneRow(platformq.New(tx).DeferPush(ctx, msg, pushAuthDelay.Seconds(), r.TenantID, r.ID))
		})
	}
	w.Log.WarnContext(ctx, "push send failed", slog.String("event", r.Event), slog.Int64("tenant_id", r.TenantID),
		slog.Int64("notification_id", r.ID), slog.String("error", msg))
	if r.Attempts+1 >= pushMaxAttempts {
		return done("failed", &msg)
	}
	return w.DB(ctx, func(tx pgx.Tx) error {
		return oneRow(platformq.New(tx).RetryNotification(ctx, msg, pushRetryDelay(r.Attempts).Seconds(), r.TenantID, r.ID))
	})
}

// noTokenReason: why a row with nowhere to go is skipped. The SMS fallback (docs/05 §6) needs a DLT template per
// event, which doesn't exist yet (docs/08 M4.4 follow-up).
func noTokenReason(r platformq.ClaimPushRow) string {
	if r.GuardianID != nil && r.SmsFallback {
		return "no live push token (SMS fallback: no DLT template for this event yet)"
	}
	return "no live push token"
}
