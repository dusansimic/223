package sender

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/dusansimic/223/backend/internal/db/sqlc"
	"github.com/dusansimic/223/backend/internal/metrics"
)

// process handles one claimed delivery. It reports whether a send was
// attempted (and so the inter-send gap applies).
func (s *Sender) process(ctx context.Context, d sqlc.Delivery, log zerolog.Logger) bool {
	// Persist outcomes even when ctx is canceled mid-send.
	dctx, cancelDB := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancelDB()
	log = log.With().Int64("delivery", d.ID).Int16("attempt", d.Attempts).Logger()

	msg, err := s.q.GetMessageBodyForDelivery(dctx, d.MessageID)
	switch {
	case isNoRows(err) || (err == nil && msg.Status == sqlc.MessageStatusArchived):
		reason := reasonMessageGone
		if err := s.q.CancelDeliveryByID(dctx, sqlc.CancelDeliveryByIDParams{ID: d.ID, Reason: &reason}); err != nil {
			log.Error().Err(err).Msg("cancel delivery failed")
			return false
		}
		s.observe(metrics.ResultCanceled, metrics.ReasonNone)
		return false
	case err != nil:
		log.Error().Err(err).Msg("load message body failed")
		s.retryLater(dctx, d, "load message: "+err.Error())
		return false
	}

	sctx, cancel := context.WithTimeout(ctx, s.opts.SendTimeout)
	start := time.Now()
	sendErr := s.ts.SendText(sctx, d.AccountID, d.GroupJid, d.WaMessageID, msg.Body)
	elapsed := time.Since(start)
	cancel()

	if sendErr == nil {
		s.markSent(dctx, d, msg.Body, elapsed, log)
		return true
	}
	if ctx.Err() != nil { // worker stopped or shutting down: not the delivery's fault
		_ = s.q.MarkDeliveryRetry(dctx, sqlc.MarkDeliveryRetryParams{ // best effort on shutdown
			ID: d.ID, NextAttemptAt: s.opts.Now(), LastError: ptr(reasonInterrupted),
		})
		return false
	}
	if s.m != nil {
		s.m.ObserveSend(false, elapsed)
	}
	s.markFailure(dctx, d, sendErr, log)
	return true
}

func (s *Sender) markSent(ctx context.Context, d sqlc.Delivery, body string, elapsed time.Duration, log zerolog.Logger) {
	sentAt := s.opts.Now()
	if err := s.q.MarkDeliverySent(ctx, sqlc.MarkDeliverySentParams{ID: d.ID, BodySnapshot: &body, SentAt: &sentAt}); err != nil {
		log.Error().Err(err).Msg("mark sent failed")
		return
	}
	log.Info().Str("group", d.GroupJid).Msg("delivery sent")
	if s.m != nil {
		s.m.ObserveSend(true, elapsed)
		s.m.Observe(metrics.ResultSent, metrics.ReasonNone)
		s.m.ObserveLag(sentAt.Sub(d.ScheduledFor))
		s.m.ObserveAttempts(int(d.Attempts))
	}
}

func (s *Sender) markFailure(ctx context.Context, d sqlc.Delivery, sendErr error, log zerolog.Logger) {
	reason, retryable := Classify(sendErr)
	text := truncate(sendErr.Error())
	attempts := int(d.Attempts)
	if !retryable || attempts >= s.opts.MaxAttempts {
		if err := s.q.MarkDeliveryFailed(ctx, sqlc.MarkDeliveryFailedParams{ID: d.ID, LastError: &text}); err != nil {
			log.Error().Err(err).Msg("mark failed failed")
			return
		}
		log.Warn().Str("reason", reason).Err(sendErr).Msg("delivery failed")
		s.observe(metrics.ResultFailed, reason)
		if s.m != nil {
			s.m.ObserveAttempts(attempts)
		}
		return
	}
	next := s.opts.Now().Add(s.opts.Backoff(attempts))
	if err := s.q.MarkDeliveryRetry(ctx, sqlc.MarkDeliveryRetryParams{ID: d.ID, NextAttemptAt: next, LastError: &text}); err != nil {
		log.Error().Err(err).Msg("mark retry failed")
		return
	}
	log.Warn().Str("reason", reason).Time("next", next).Err(sendErr).Msg("delivery will be retried")
	s.observe(metrics.ResultRetry, reason)
}

// retryLater re-queues a claimed delivery after an internal error.
func (s *Sender) retryLater(ctx context.Context, d sqlc.Delivery, text string) {
	next := s.opts.Now().Add(s.opts.Backoff(int(d.Attempts)))
	_ = s.q.MarkDeliveryRetry(ctx, sqlc.MarkDeliveryRetryParams{ID: d.ID, NextAttemptAt: next, LastError: ptr(truncate(text))})
}

func (s *Sender) observe(result, reason string) {
	if s.m != nil {
		s.m.Observe(result, reason)
	}
}

func ptr[T any](v T) *T { return &v }
