// Package wa manages WhatsApp (whatsmeow) accounts: pairing, connection
// lifecycle, group sync and sending. See docs/plan.html section 8.
package wa

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"github.com/dusan/wasched/backend/internal/db/sqlc"
	"github.com/dusan/wasched/backend/internal/metrics"
)

// Errors returned by the manager.
var (
	ErrPairingInProgress = errors.New("wa: pairing already in progress")
	ErrAlreadyLinked     = errors.New("wa: account already linked")
	ErrSyncRateLimited   = errors.New("wa: group sync rate limited")
	ErrNotConnected      = errors.New("wa: account not connected")
	ErrNotLinked         = errors.New("wa: account not linked")
)

const (
	manualSyncInterval = 60 * time.Second
	syncDebounce       = 5 * time.Minute
	sendTimeout        = 90 * time.Second
	reasonUnlinked     = "account_unlinked"
)

// account is the in-memory state of one wa_accounts row.
type account struct {
	id     int64
	userID int64

	syncMu sync.Mutex // serializes group syncs

	mu         sync.Mutex
	cli        *whatsmeow.Client
	status     string
	detail     string
	lastManual time.Time
	lastSync   time.Time
	parents    map[string]string
}

func (a *account) client() *whatsmeow.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cli
}

// Manager owns all WhatsApp clients.
type Manager struct {
	ctx       context.Context //nolint:containedctx // lifetime context for background work
	container *sqlstore.Container
	pool      *pgxpool.Pool
	q         *sqlc.Queries
	m         *metrics.WAMetrics
	log       zerolog.Logger

	mu       sync.RWMutex
	accounts map[int64]*account
	pairing  map[int64]struct{} // userIDs with an active pairing
	subs     []func(accountID int64, status string)
}

// New prepares the whatsmeow store (running its migrations) and device props.
// ctx bounds the lifetime of background work (event handlers, syncs).
func New(ctx context.Context, sqlDB *sql.DB, pool *pgxpool.Pool, q *sqlc.Queries, m *metrics.WAMetrics, log zerolog.Logger) (*Manager, error) {
	log = log.With().Str("component", "wa").Logger()
	container := sqlstore.NewWithDB(sqlDB, "postgres", waLog.Zerolog(log.With().Str("lib", "whatsmeow").Logger()))
	if err := container.Upgrade(ctx); err != nil {
		return nil, fmt.Errorf("upgrade whatsmeow store: %w", err)
	}
	store.DeviceProps.Os = proto.String("wasched")
	store.DeviceProps.RequireFullSync = proto.Bool(false)
	if hs := store.DeviceProps.HistorySyncConfig; hs != nil {
		hs.FullSyncDaysLimit = proto.Uint32(1)
		hs.FullSyncSizeMbLimit = proto.Uint32(1)
		hs.RecentSyncDaysLimit = proto.Uint32(1)
		hs.StorageQuotaMb = proto.Uint32(16)
	}
	return &Manager{
		ctx: ctx, container: container, pool: pool, q: q, m: m, log: log,
		accounts: map[int64]*account{}, pairing: map[int64]struct{}{},
	}, nil
}

// Start loads all accounts and connects the linked ones (non-blocking).
func (m *Manager) Start(ctx context.Context) error {
	accs, err := m.q.ListAccounts(ctx)
	if err != nil {
		return fmt.Errorf("list accounts: %w", err)
	}
	for _, row := range accs {
		a := m.ensureAccount(row.ID, row.UserID, string(row.Status), derefStr(row.StatusDetail))
		if row.DeviceJid == nil {
			continue
		}
		jid, err := types.ParseJID(*row.DeviceJid)
		var dev *store.Device
		if err == nil {
			dev, err = m.container.GetDevice(ctx, jid)
		}
		if err != nil {
			m.log.Error().Err(err).Int64("account", row.ID).Msg("load device failed")
			m.setStatus(ctx, a, string(sqlc.WaStatusDisconnected), "load device: "+err.Error())
			continue
		}
		if dev == nil {
			m.log.Warn().Int64("account", row.ID).Msg("device missing, marking logged out")
			m.markUnlinked(ctx, a, sqlc.WaStatusLoggedOut)
			continue
		}
		cli := m.newClient(dev)
		m.attach(a, cli)
		m.setStatus(ctx, a, string(sqlc.WaStatusConnecting), "")
		if err := cli.Connect(); err != nil {
			m.log.Error().Err(err).Int64("account", row.ID).Msg("connect failed")
			m.setStatus(ctx, a, string(sqlc.WaStatusDisconnected), "connect: "+err.Error())
		}
	}
	return nil
}

// Close disconnects all clients.
func (m *Manager) Close() {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, a := range m.accounts {
		if cli := a.client(); cli != nil {
			cli.Disconnect()
		}
	}
}

func (m *Manager) newClient(dev *store.Device) *whatsmeow.Client {
	cli := whatsmeow.NewClient(dev, waLog.Zerolog(m.log.With().Str("lib", "whatsmeow").Logger()))
	cli.ManualHistorySyncDownload = true
	return cli
}

func (m *Manager) ensureAccount(id, userID int64, status, detail string) *account {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[id]
	if !ok {
		a = &account{id: id, userID: userID, status: status, detail: detail, parents: map[string]string{}}
		m.accounts[id] = a
	}
	return a
}

func (m *Manager) acct(id int64) *account {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.accounts[id]
}

func (m *Manager) acctByUser(ctx context.Context, userID int64) (*account, error) {
	row, err := m.q.GetOrCreateAccountForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get account: %w", err)
	}
	return m.ensureAccount(row.ID, row.UserID, string(row.Status), derefStr(row.StatusDetail)), nil
}

// OnStatusChange registers a callback invoked (synchronously) after every
// account status change. Callbacks must not block.
func (m *Manager) OnStatusChange(fn func(accountID int64, status string)) {
	m.mu.Lock()
	m.subs = append(m.subs, fn)
	m.mu.Unlock()
}

// StatusCounts reports in-memory account counts by status (metrics.StatusSource).
func (m *Manager) StatusCounts() map[string]int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]int{}
	for _, a := range m.accounts {
		a.mu.Lock()
		out[a.status]++
		a.mu.Unlock()
	}
	return out
}

// AccountStatuses returns the in-memory status of every account by ID.
func (m *Manager) AccountStatuses() map[int64]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[int64]string, len(m.accounts))
	for id, a := range m.accounts {
		a.mu.Lock()
		out[id] = a.status
		a.mu.Unlock()
	}
	return out
}

// Status returns the in-memory status and detail of an account.
func (m *Manager) Status(accountID int64) (status, detail string, ok bool) {
	a := m.acct(accountID)
	if a == nil {
		return "", "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status, a.detail, true
}

// setStatus writes status to the DB and memory, then notifies subscribers.
func (m *Manager) setStatus(ctx context.Context, a *account, status, detail string) {
	var d *string
	if detail != "" {
		d = &detail
	}
	if err := m.q.SetAccountStatus(ctx, sqlc.SetAccountStatusParams{Status: sqlc.WaStatus(status), Detail: d, ID: a.id}); err != nil {
		m.log.Error().Err(err).Int64("account", a.id).Msg("set status failed")
	}
	m.setMem(a, status, detail)
}

func (m *Manager) setMem(a *account, status, detail string) {
	a.mu.Lock()
	changed := a.status != status
	a.status, a.detail = status, detail
	a.mu.Unlock()
	if !changed {
		return
	}
	m.mu.RLock()
	subs := append([]func(int64, string){}, m.subs...)
	m.mu.RUnlock()
	for _, fn := range subs {
		fn(a.id, status)
	}
}

// markUnlinked clears the link, sets the status and cancels pending deliveries.
func (m *Manager) markUnlinked(ctx context.Context, a *account, status sqlc.WaStatus) {
	a.mu.Lock()
	a.cli = nil
	a.mu.Unlock()
	if err := m.q.SetAccountUnlinked(ctx, sqlc.SetAccountUnlinkedParams{Status: status, ID: a.id}); err != nil {
		m.log.Error().Err(err).Int64("account", a.id).Msg("set unlinked failed")
	}
	reason := reasonUnlinked
	n, err := m.q.CancelPendingForAccount(ctx, sqlc.CancelPendingForAccountParams{Reason: &reason, AccountID: a.id})
	if err != nil {
		m.log.Error().Err(err).Int64("account", a.id).Msg("cancel pending failed")
	} else if n > 0 {
		m.log.Info().Int64("account", a.id).Int64("canceled", n).Msg("canceled pending deliveries")
	}
	m.setMem(a, string(status), "")
}

// attach registers cli as the account's live client with the event handler.
func (m *Manager) attach(a *account, cli *whatsmeow.Client) {
	a.mu.Lock()
	a.cli = cli
	a.mu.Unlock()
	cli.AddEventHandler(func(evt any) { m.handleEvent(a, cli, evt) })
}

func (m *Manager) handleEvent(a *account, cli *whatsmeow.Client, evt any) {
	if a.client() != cli { // stale client (unlinked or replaced)
		return
	}
	if name := eventMetric(evt); name != "" && m.m != nil {
		m.m.Event(name)
	}
	switch e := evt.(type) {
	case *events.JoinedGroup:
		info := e.GroupInfo
		go func() {
			ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
			defer cancel()
			m.upsertInfo(ctx, a, cli, &info)
		}()
		return
	case *events.GroupInfo:
		m.handleGroupInfo(a, cli, e)
		return
	}
	status, detail, ok := statusForEvent(evt)
	if !ok {
		return
	}
	switch status {
	case string(sqlc.WaStatusLoggedOut):
		m.log.Warn().Int64("account", a.id).Msg("logged out by WhatsApp")
		cli.Disconnect()
		m.markUnlinked(m.ctx, a, sqlc.WaStatusLoggedOut)
		return
	case string(sqlc.WaStatusDisconnected):
		if _, isDisc := evt.(*events.Disconnected); isDisc && keepsDetail(a) {
			return // do not mask ban / stream-replaced with a plain disconnect
		}
	}
	m.setStatus(m.ctx, a, status, detail)
	if status == string(sqlc.WaStatusConnected) {
		go m.autoSync(a, metrics.SyncConnect)
	}
}

func keepsDetail(a *account) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status == string(sqlc.WaStatusBanned) ||
		(a.status == string(sqlc.WaStatusDisconnected) && a.detail == detailStreamReplaced)
}

func (m *Manager) handleGroupInfo(a *account, cli *whatsmeow.Client, e *events.GroupInfo) {
	self := selfIDs(cli)
	switch {
	case e.Delete != nil && e.Delete.Deleted,
		self.matches(e.Leave...):
		go m.markLeft(m.ctx, a.id, e.JID)
	case e.Name != nil, e.Announce != nil, e.Link != nil, e.Unlink != nil,
		self.matches(e.Promote...), self.matches(e.Demote...), self.matches(e.Join...):
		go m.refreshGroup(a, cli, e.JID)
	}
}

// Client returns the live client of an account, only if connected and logged in.
func (m *Manager) Client(accountID int64) (*whatsmeow.Client, bool) {
	a := m.acct(accountID)
	if a == nil {
		return nil, false
	}
	cli := a.client()
	if cli == nil || !cli.IsConnected() || !cli.IsLoggedIn() {
		return nil, false
	}
	return cli, true
}

// SendText sends a plain text message to a group, checking send permissions.
func (m *Manager) SendText(ctx context.Context, accountID int64, groupJID, msgID, body string) error {
	cli, ok := m.Client(accountID)
	if !ok {
		return ErrNotConnected
	}
	to, err := types.ParseJID(groupJID)
	if err != nil {
		return fmt.Errorf("parse group jid: %w", err)
	}
	_, err = cli.SendMessage(ctx, to, &waE2E.Message{Conversation: proto.String(body)}, whatsmeow.SendRequestExtra{
		ID: types.MessageID(msgID), Timeout: sendTimeout, CheckPermissions: true,
	})
	return err
}

// NewMessageID returns a fresh WhatsApp message ID (account-bound when a client exists).
func (m *Manager) NewMessageID(accountID int64) string {
	if a := m.acct(accountID); a != nil {
		if cli := a.client(); cli != nil && cli.Store != nil && cli.Store.ID != nil {
			return cli.GenerateMessageID()
		}
	}
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return whatsmeow.WebMessageIDPrefix + strings.ToUpper(hex.EncodeToString(b))
}

// Unlink logs the user's account out of WhatsApp and clears the link.
func (m *Manager) Unlink(ctx context.Context, userID int64) error {
	a, err := m.acctByUser(ctx, userID)
	if err != nil {
		return err
	}
	a.mu.Lock()
	cli := a.cli
	a.cli = nil // detach first so library events are ignored
	a.mu.Unlock()
	if cli != nil {
		if err := cli.Logout(ctx); err != nil {
			m.log.Warn().Err(err).Int64("account", a.id).Msg("logout failed, clearing local state")
			cli.Disconnect()
			if cli.Store != nil && cli.Store.ID != nil {
				if derr := cli.Store.Delete(ctx); derr != nil {
					m.log.Warn().Err(derr).Msg("delete device failed")
				}
			}
		}
	}
	m.markUnlinked(ctx, a, sqlc.WaStatusUnlinked)
	return nil
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
