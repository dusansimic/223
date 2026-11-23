package wa

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"github.com/dusansimic/223/backend/internal/db/sqlc"
	"github.com/dusansimic/223/backend/internal/metrics"
)

// SelfIDs are the account's own identities (phone-number and LID JIDs).
type SelfIDs struct {
	PN  types.JID
	LID types.JID
}

func (s SelfIDs) matches(jids ...types.JID) bool {
	for _, j := range jids {
		if j.User == "" {
			continue
		}
		if (s.PN.User != "" && j.User == s.PN.User) || (s.LID.User != "" && j.User == s.LID.User) {
			return true
		}
	}
	return false
}

// GroupRow is a wa_groups row derived from WhatsApp group info.
type GroupRow struct {
	JID              string
	Name             string
	CommunityJID     *string
	CommunityName    *string
	IsAnnounce       bool
	SelfIsAdmin      bool
	IsDefaultSub     bool
	ParticipantCount int32
}

// mapGroups converts group infos into rows, skipping community parent groups.
// parentLookup resolves a community name for a parent JID ("" if unknown).
func mapGroups(self SelfIDs, infos []*types.GroupInfo, parentLookup func(types.JID) string) []GroupRow {
	rows := make([]GroupRow, 0, len(infos))
	for _, g := range infos {
		if g == nil || g.IsParent {
			continue
		}
		row := GroupRow{
			JID:          g.JID.String(),
			Name:         g.Name,
			IsAnnounce:   g.IsAnnounce,
			IsDefaultSub: g.IsDefaultSubGroup,
		}
		n := g.ParticipantCount
		if n == 0 {
			n = len(g.Participants)
		}
		row.ParticipantCount = int32(n) //nolint:gosec // group sizes are small
		if !g.LinkedParentJID.IsEmpty() {
			pj := g.LinkedParentJID.String()
			row.CommunityJID = &pj
			if parentLookup != nil {
				if name := parentLookup(g.LinkedParentJID); name != "" {
					row.CommunityName = &name
				}
			}
		}
		for _, p := range g.Participants {
			if (p.IsAdmin || p.IsSuperAdmin) && self.matches(p.JID, p.PhoneNumber, p.LID) {
				row.SelfIsAdmin = true
				break
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func selfIDs(cli *whatsmeow.Client) SelfIDs {
	if cli == nil || cli.Store == nil {
		return SelfIDs{}
	}
	s := SelfIDs{LID: cli.Store.GetLID()}
	if cli.Store.ID != nil {
		s.PN = *cli.Store.ID
	}
	return s
}

// parentResolver returns a lookup using cache first, then GetGroupInfo.
func (m *Manager) parentResolver(ctx context.Context, a *account, cli *whatsmeow.Client) func(types.JID) string {
	return func(j types.JID) string {
		key := j.String()
		a.mu.Lock()
		name, ok := a.parents[key]
		a.mu.Unlock()
		if ok {
			return name
		}
		info, err := cli.GetGroupInfo(ctx, j)
		if err != nil || info == nil {
			return ""
		}
		a.mu.Lock()
		a.parents[key] = info.Name
		a.mu.Unlock()
		return info.Name
	}
}

// SyncGroups fetches the joined groups from WhatsApp and stores them.
// trigger is one of metrics.SyncConnect, SyncManual, SyncEvent. Manual
// triggers are rate limited to one per minute per account.
func (m *Manager) SyncGroups(ctx context.Context, accountID int64, trigger string) (n int, err error) {
	a := m.acct(accountID)
	if a == nil {
		return 0, ErrNotConnected
	}
	cli := a.client()
	if cli == nil {
		return 0, ErrNotConnected
	}
	if trigger == metrics.SyncManual {
		a.mu.Lock()
		if !a.lastManual.IsZero() && time.Since(a.lastManual) < manualSyncInterval {
			a.mu.Unlock()
			return 0, ErrSyncRateLimited
		}
		a.lastManual = time.Now()
		a.mu.Unlock()
	}
	a.syncMu.Lock()
	defer a.syncMu.Unlock()

	start := time.Now()
	defer func() {
		if m.m != nil {
			m.m.GroupSync(trigger, err == nil, time.Since(start))
		}
	}()

	infos, err := cli.GetJoinedGroups(ctx)
	if err != nil {
		return 0, fmt.Errorf("get joined groups: %w", err)
	}
	parents := map[string]string{}
	for _, g := range infos {
		if g != nil && g.IsParent {
			parents[g.JID.String()] = g.Name
		}
	}
	a.mu.Lock()
	a.parents = parents
	a.mu.Unlock()

	rows := mapGroups(selfIDs(cli), infos, m.parentResolver(ctx, a, cli))
	if err := m.storeGroups(ctx, accountID, rows); err != nil {
		return 0, err
	}
	a.mu.Lock()
	a.lastSync = time.Now()
	a.mu.Unlock()
	return len(rows), nil
}

func upsertParams(accountID int64, r GroupRow) sqlc.UpsertGroupParams {
	pc := r.ParticipantCount
	return sqlc.UpsertGroupParams{
		AccountID: accountID, Jid: r.JID, Name: r.Name,
		CommunityJid: r.CommunityJID, CommunityName: r.CommunityName,
		IsAnnounce: r.IsAnnounce, SelfIsAdmin: r.SelfIsAdmin, IsDefaultSub: r.IsDefaultSub,
		ParticipantCount: &pc,
	}
}

func (m *Manager) storeGroups(ctx context.Context, accountID int64, rows []GroupRow) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := m.q.WithTx(tx)
	jids := make([]string, 0, len(rows))
	for _, r := range rows {
		if err := q.UpsertGroup(ctx, upsertParams(accountID, r)); err != nil {
			return fmt.Errorf("upsert group: %w", err)
		}
		jids = append(jids, r.JID)
	}
	if _, err := q.MarkGroupsLeftExcept(ctx, sqlc.MarkGroupsLeftExceptParams{AccountID: accountID, Jids: jids}); err != nil {
		return fmt.Errorf("mark left: %w", err)
	}
	if err := q.SetGroupsSynced(ctx, accountID); err != nil {
		return fmt.Errorf("set synced: %w", err)
	}
	return tx.Commit(ctx)
}

// autoSync runs a debounced sync (skipped if one succeeded within syncDebounce).
func (m *Manager) autoSync(a *account, trigger string) {
	a.mu.Lock()
	recent := !a.lastSync.IsZero() && time.Since(a.lastSync) < syncDebounce
	a.mu.Unlock()
	if recent {
		return
	}
	if _, err := m.SyncGroups(m.ctx, a.id, trigger); err != nil {
		m.log.Warn().Err(err).Int64("account", a.id).Msg("group sync failed")
	}
}

// refreshGroup re-fetches one group after an event and upserts or marks it left.
func (m *Manager) refreshGroup(a *account, cli *whatsmeow.Client, jid types.JID) {
	start := time.Now()
	ok := false
	defer func() {
		if m.m != nil {
			m.m.GroupSync(metrics.SyncEvent, ok, time.Since(start))
		}
	}()
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer cancel()
	info, err := cli.GetGroupInfo(ctx, jid)
	switch {
	case errors.Is(err, whatsmeow.ErrNotInGroup), errors.Is(err, whatsmeow.ErrGroupNotFound):
		ok = true
		m.markLeft(ctx, a.id, jid)
		return
	case err != nil:
		m.log.Warn().Err(err).Str("group", jid.String()).Msg("refresh group failed")
		return
	}
	ok = m.upsertInfo(ctx, a, cli, info)
}

func (m *Manager) markLeft(ctx context.Context, accountID int64, jid types.JID) {
	if err := m.q.MarkGroupLeft(ctx, sqlc.MarkGroupLeftParams{AccountID: accountID, Jid: jid.String()}); err != nil {
		m.log.Warn().Err(err).Msg("mark group left failed")
	}
}

func (m *Manager) upsertInfo(ctx context.Context, a *account, cli *whatsmeow.Client, info *types.GroupInfo) bool {
	rows := mapGroups(selfIDs(cli), []*types.GroupInfo{info}, m.parentResolver(ctx, a, cli))
	if info.IsParent {
		a.mu.Lock()
		a.parents[info.JID.String()] = info.Name
		a.mu.Unlock()
	}
	for _, r := range rows {
		if err := m.q.UpsertGroup(ctx, upsertParams(a.id, r)); err != nil {
			m.log.Warn().Err(err).Msg("upsert group failed")
			return false
		}
	}
	return true
}
