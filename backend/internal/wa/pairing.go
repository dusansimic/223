package wa

import (
	"context"
	"fmt"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/dusansimic/223/backend/internal/db/sqlc"
	"github.com/dusansimic/223/backend/internal/metrics"
)

// Pairing event types.
const (
	PairingQR        = "qr"
	PairingPhoneCode = "phone_code"
	PairingHeartbeat = "heartbeat"
	PairingSuccess   = "success"
	PairingTimeout   = "timeout"
	PairingError     = "error"
)

const (
	heartbeatInterval = 15 * time.Second
	paySuccessWait    = 15 * time.Second
)

// PairingEvent is one message of a pairing stream.
type PairingEvent struct {
	Type    string // qr|phone_code|heartbeat|success|timeout|error
	Code    string
	Timeout time.Duration
	Err     string
}

// StartQRPairing starts QR pairing for the user's account. The channel closes
// when pairing ends (success, timeout, error) or ctx is canceled.
func (m *Manager) StartQRPairing(ctx context.Context, userID int64) (<-chan PairingEvent, error) {
	return m.startPairing(ctx, userID, "")
}

// StartPhonePairing is like StartQRPairing but yields an 8-character code to
// enter on the phone. phone is international digits without a leading 0 or +.
func (m *Manager) StartPhonePairing(ctx context.Context, userID int64, phone string) (<-chan PairingEvent, error) {
	if phone == "" {
		return nil, fmt.Errorf("wa: empty phone number")
	}
	return m.startPairing(ctx, userID, phone)
}

func (m *Manager) beginPairing(userID int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.pairing[userID]; busy {
		return false
	}
	m.pairing[userID] = struct{}{}
	return true
}

func (m *Manager) endPairing(userID int64) {
	m.mu.Lock()
	delete(m.pairing, userID)
	m.mu.Unlock()
}

func (m *Manager) startPairing(ctx context.Context, userID int64, phone string) (<-chan PairingEvent, error) {
	if !m.beginPairing(userID) {
		return nil, ErrPairingInProgress
	}
	started := false
	defer func() {
		if !started {
			m.endPairing(userID)
		}
	}()
	a, err := m.acctByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	row, err := m.q.GetAccountByID(ctx, a.id)
	if err != nil {
		return nil, fmt.Errorf("get account: %w", err)
	}
	if row.DeviceJid != nil {
		return nil, ErrAlreadyLinked
	}

	cli := m.newClient(m.container.NewDevice())
	paired := make(chan *events.PairSuccess, 1)
	refresh := make(chan *events.PairCodeRefresh, 1)
	hid := cli.AddEventHandler(func(evt any) {
		switch e := evt.(type) {
		case *events.PairSuccess:
			select {
			case paired <- e:
			default:
			}
		case *events.PairCodeRefresh:
			select {
			case refresh <- e:
			default:
			}
		}
	})
	qrCh, err := cli.GetQRChannel(ctx)
	if err != nil {
		return nil, fmt.Errorf("get qr channel: %w", err)
	}
	if err := cli.Connect(); err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	m.setStatus(ctx, a, string(sqlc.WaStatusPairing), "")

	method := metrics.PairingQR
	if phone != "" {
		method = metrics.PairingPhone
	}
	out := make(chan PairingEvent, 8)
	started = true
	go func() {
		defer m.endPairing(userID)
		defer close(out)
		result, last := m.runPairing(ctx, a, cli, qrCh, paired, refresh, phone, out)
		if m.m != nil {
			m.m.Pairing(method, result)
		}
		if result == metrics.PairingSuccess {
			cli.RemoveEventHandler(hid)
		} else {
			cli.Disconnect()
			m.setStatus(m.ctx, a, string(sqlc.WaStatusUnlinked), "")
		}
		if last != nil {
			select {
			case out <- *last:
			case <-ctx.Done():
			}
		}
	}()
	return out, nil
}

func emit(ctx context.Context, out chan<- PairingEvent, ev PairingEvent) bool {
	select {
	case out <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// runPairing drives the pairing session, returning the metric result and an
// optional terminal event to emit after cleanup.
func (m *Manager) runPairing(ctx context.Context, a *account, cli *whatsmeow.Client, qrCh <-chan whatsmeow.QRChannelItem,
	paired <-chan *events.PairSuccess, refresh <-chan *events.PairCodeRefresh, phone string, out chan<- PairingEvent,
) (string, *PairingEvent) {
	fail := func(msg string) (string, *PairingEvent) {
		return metrics.PairingError, &PairingEvent{Type: PairingError, Err: msg}
	}
	hb := time.NewTicker(heartbeatInterval)
	defer hb.Stop()
	phoneDone := phone == ""
	// pairPhone requests a phone-link code and emits it. show controls the
	// push notification on the phone (only for the first code).
	pairPhone := func(show bool) (string, *PairingEvent) {
		code, err := cli.PairPhone(ctx, phone, show, whatsmeow.PairClientChrome, "Chrome (Linux)")
		if err != nil {
			return fail("pair phone: " + err.Error())
		}
		if !emit(ctx, out, PairingEvent{Type: PairingPhoneCode, Code: code}) {
			return metrics.PairingCanceled, nil
		}
		return "", nil
	}
	for {
		select {
		case <-ctx.Done():
			return metrics.PairingCanceled, nil
		case <-hb.C:
			if !emit(ctx, out, PairingEvent{Type: PairingHeartbeat}) {
				return metrics.PairingCanceled, nil
			}
		case ps := <-paired:
			return m.finishPairing(ctx, a, cli, ps, out)
		case r := <-refresh:
			// Only phone-code pairing has a code to refresh; QR codes rotate by themselves.
			if phone == "" {
				continue
			}
			if r.ForceManualRefresh {
				return fail("pairing code expired, request a new code")
			}
			if res, ev := pairPhone(false); res != "" {
				return res, ev
			}
		case item, ok := <-qrCh:
			if !ok {
				select {
				case ps := <-paired:
					return m.finishPairing(ctx, a, cli, ps, out)
				case <-time.After(5 * time.Second):
					return fail("pairing channel closed")
				case <-ctx.Done():
					return metrics.PairingCanceled, nil
				}
			}
			switch item.Event {
			case whatsmeow.QRChannelEventCode:
				if !phoneDone {
					phoneDone = true
					if res, ev := pairPhone(true); res != "" {
						return res, ev
					}
				} else if phone == "" {
					if !emit(ctx, out, PairingEvent{Type: PairingQR, Code: item.Code, Timeout: item.Timeout}) {
						return metrics.PairingCanceled, nil
					}
				}
			case whatsmeow.QRChannelSuccess.Event:
				select {
				case ps := <-paired:
					return m.finishPairing(ctx, a, cli, ps, out)
				case <-time.After(paySuccessWait):
					return fail("pair success event missing")
				case <-ctx.Done():
					return metrics.PairingCanceled, nil
				}
			case whatsmeow.QRChannelTimeout.Event:
				return metrics.PairingTimeout, &PairingEvent{Type: PairingTimeout}
			case whatsmeow.QRChannelEventError:
				msg := "pairing error"
				if item.Error != nil {
					msg = item.Error.Error()
				}
				return fail(msg)
			case whatsmeow.QRChannelErrUnexpectedEvent.Event,
				whatsmeow.QRChannelClientOutdated.Event,
				whatsmeow.QRChannelScannedWithoutMultidevice.Event:
				return fail(item.Event)
			default: // passkey-* and unknown: informational
			}
		}
	}
}

func (m *Manager) finishPairing(ctx context.Context, a *account, cli *whatsmeow.Client, ps *events.PairSuccess, out chan<- PairingEvent) (string, *PairingEvent) {
	jid := ps.ID.String()
	phone := ps.ID.User
	push := cli.Store.PushName
	if push == "" {
		push = ps.BusinessName
	}
	var pushPtr *string
	if push != "" {
		pushPtr = &push
	}
	// Use the manager context: the caller's ctx may be canceled right after success.
	if _, err := m.q.SetAccountLinked(m.ctx, sqlc.SetAccountLinkedParams{DeviceJid: &jid, Phone: &phone, PushName: pushPtr, ID: a.id}); err != nil {
		cli.Disconnect()
		return metrics.PairingError, &PairingEvent{Type: PairingError, Err: "save link: " + err.Error()}
	}
	m.attach(a, cli)
	m.setStatus(m.ctx, a, string(sqlc.WaStatusConnected), "")
	go m.syncWhenReady(a)
	emit(ctx, out, PairingEvent{Type: PairingSuccess})
	return metrics.PairingSuccess, nil
}

// syncWhenReady waits for the post-pairing reconnect, then syncs groups once.
func (m *Manager) syncWhenReady(a *account) {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(time.Second):
		}
		if _, ok := m.Client(a.id); ok {
			m.autoSync(a, metrics.SyncConnect)
			return
		}
	}
}
