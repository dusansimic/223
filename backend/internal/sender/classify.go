// Package sender executes deliveries: one worker per connected account claims
// pending rows, sends them with spacing and classifies failures. See
// docs/plan.html section 7.
package sender

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"go.mau.fi/whatsmeow"

	"github.com/dusan/wasched/backend/internal/metrics"
	"github.com/dusan/wasched/backend/internal/wa"
)

// Classify maps a send error to a metrics reason and whether the delivery
// should be retried. Unknown errors are retried (bounded by MaxAttempts).
// It is the single source of truth for both retry logic and the reason label.
func Classify(err error) (reason string, retryable bool) {
	var disc *whatsmeow.DisconnectedError
	var iq *whatsmeow.IQError
	switch {
	// Permanent.
	case errors.Is(err, whatsmeow.ErrNotLoggedIn):
		return metrics.ReasonNotLoggedIn, false
	case errors.Is(err, whatsmeow.ErrNoPermissionInGroup):
		return metrics.ReasonNoPermission, false
	case errors.Is(err, whatsmeow.ErrNotInGroup):
		return metrics.ReasonNotInGroup, false
	case errors.Is(err, whatsmeow.ErrGroupNotFound), errors.Is(err, whatsmeow.ErrIQNotFound):
		return metrics.ReasonGroupNotFound, false
	case errors.Is(err, whatsmeow.ErrIQForbidden), errors.Is(err, whatsmeow.ErrIQNotAuthorized):
		return metrics.ReasonForbidden, false

	// Retryable.
	case errors.Is(err, wa.ErrNotConnected), errors.Is(err, whatsmeow.ErrNotConnected),
		errors.Is(err, whatsmeow.ErrIQDisconnected), errors.As(err, &disc):
		return metrics.ReasonDisconnected, true
	case errors.Is(err, whatsmeow.ErrMessageTimedOut), errors.Is(err, whatsmeow.ErrIQTimedOut),
		errors.Is(err, context.DeadlineExceeded):
		return metrics.ReasonTimeout, true
	case errors.Is(err, whatsmeow.ErrIQRateOverLimit):
		return metrics.ReasonRateLimited, true
	case errors.Is(err, whatsmeow.ErrIQInternalServerError), errors.Is(err, whatsmeow.ErrIQServiceUnavailable),
		errors.Is(err, whatsmeow.ErrIQPartialServerError):
		return metrics.ReasonServerError, true
	case errors.As(err, &iq) && iq.Code >= 500:
		return metrics.ReasonServerError, true
	case errors.Is(err, whatsmeow.ErrServerReturnedError):
		return classifyServerCode(err)
	}
	return metrics.ReasonOther, true
}

// classifyServerCode handles "server returned error <code>" from SendMessage.
func classifyServerCode(err error) (string, bool) {
	msg := err.Error()
	code, perr := strconv.Atoi(msg[strings.LastIndexByte(msg, ' ')+1:])
	switch {
	case perr != nil:
		return metrics.ReasonServerError, true
	case code == 429:
		return metrics.ReasonRateLimited, true
	case code == 401 || code == 403:
		return metrics.ReasonForbidden, false
	case code >= 500:
		return metrics.ReasonServerError, true
	}
	return metrics.ReasonOther, true
}
