package sender_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"

	"github.com/dusansimic/223/backend/internal/metrics"
	"github.com/dusansimic/223/backend/internal/sender"
	"github.com/dusansimic/223/backend/internal/wa"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		reason    string
		retryable bool
	}{
		{"wa not connected", wa.ErrNotConnected, metrics.ReasonDisconnected, true},
		{"wm not connected", whatsmeow.ErrNotConnected, metrics.ReasonDisconnected, true},
		{"iq disconnected", whatsmeow.ErrIQDisconnected, metrics.ReasonDisconnected, true},
		{"disconnected error", &whatsmeow.DisconnectedError{Action: "send"}, metrics.ReasonDisconnected, true},
		{"message timed out", whatsmeow.ErrMessageTimedOut, metrics.ReasonTimeout, true},
		{"iq timed out", whatsmeow.ErrIQTimedOut, metrics.ReasonTimeout, true},
		{"deadline", context.DeadlineExceeded, metrics.ReasonTimeout, true},
		{"rate limit", whatsmeow.ErrIQRateOverLimit, metrics.ReasonRateLimited, true},
		{"iq 500", whatsmeow.ErrIQInternalServerError, metrics.ReasonServerError, true},
		{"iq 503", whatsmeow.ErrIQServiceUnavailable, metrics.ReasonServerError, true},
		{"iq 530", whatsmeow.ErrIQPartialServerError, metrics.ReasonServerError, true},
		{"iq 502 unlisted", &whatsmeow.IQError{Code: 502}, metrics.ReasonServerError, true},
		{"server returned 500", fmt.Errorf("%w %d", whatsmeow.ErrServerReturnedError, 500), metrics.ReasonServerError, true},
		{"server returned 429", fmt.Errorf("%w %d", whatsmeow.ErrServerReturnedError, 429), metrics.ReasonRateLimited, true},
		{"server returned 403", fmt.Errorf("%w %d", whatsmeow.ErrServerReturnedError, 403), metrics.ReasonForbidden, false},
		{"server returned 400", fmt.Errorf("%w %d", whatsmeow.ErrServerReturnedError, 400), metrics.ReasonOther, true},
		{"not logged in", whatsmeow.ErrNotLoggedIn, metrics.ReasonNotLoggedIn, false},
		{"no permission", whatsmeow.ErrNoPermissionInGroup, metrics.ReasonNoPermission, false},
		{"not in group", whatsmeow.ErrNotInGroup, metrics.ReasonNotInGroup, false},
		{"group not found", whatsmeow.ErrGroupNotFound, metrics.ReasonGroupNotFound, false},
		{"iq not found", whatsmeow.ErrIQNotFound, metrics.ReasonGroupNotFound, false},
		{"forbidden", whatsmeow.ErrIQForbidden, metrics.ReasonForbidden, false},
		{"not authorized", whatsmeow.ErrIQNotAuthorized, metrics.ReasonForbidden, false},
		{"wrapped", fmt.Errorf("send: %w", whatsmeow.ErrNotInGroup), metrics.ReasonNotInGroup, false},
		{"unknown", errors.New("boom"), metrics.ReasonOther, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reason, retryable := sender.Classify(c.err)
			require.Equal(t, c.reason, reason)
			require.Equal(t, c.retryable, retryable)
		})
	}
}
