package wa

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/dusansimic/223/backend/internal/metrics"
)

func runWithRefresh(ctx context.Context, phone string, r *events.PairCodeRefresh) (string, *PairingEvent) {
	refresh := make(chan *events.PairCodeRefresh, 1)
	refresh <- r
	m := &Manager{}
	return m.runPairing(ctx, nil, nil, make(chan whatsmeow.QRChannelItem),
		make(chan *events.PairSuccess), refresh, phone, make(chan PairingEvent, 8))
}

func TestRunPairingForcedRefreshFailsPhoneMode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, ev := runWithRefresh(ctx, "381601234567", &events.PairCodeRefresh{ForceManualRefresh: true})
	assert.Equal(t, metrics.PairingError, res)
	require.NotNil(t, ev)
	assert.Equal(t, PairingError, ev.Type)
	assert.Equal(t, "pairing code expired, request a new code", ev.Err)
}

func TestRunPairingRefreshIgnoredInQRMode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	res, ev := runWithRefresh(ctx, "", &events.PairCodeRefresh{ForceManualRefresh: true})
	assert.Equal(t, metrics.PairingCanceled, res)
	assert.Nil(t, ev)
}
