package sender

import (
	"context"

	"github.com/rs/zerolog"
)

// FakeSender logs sends and always succeeds (WASCHED_FAKE_SEND=true).
type FakeSender struct{ log zerolog.Logger }

// NewFake creates a FakeSender.
func NewFake(log zerolog.Logger) *FakeSender {
	return &FakeSender{log: log.With().Str("component", "fake-sender").Logger()}
}

// SendText implements TextSender.
func (f *FakeSender) SendText(_ context.Context, accountID int64, groupJID, msgID, body string) error {
	f.log.Info().Int64("account", accountID).Str("group", groupJID).Str("wa_message_id", msgID).Str("body", body).Msg("FAKE send")
	return nil
}
