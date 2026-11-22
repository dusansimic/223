package wa

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func jid(user, server string) types.JID { return types.NewJID(user, server) }

func TestMapGroups(t *testing.T) {
	self := SelfIDs{PN: jid("381601", types.DefaultUserServer), LID: jid("9999", types.HiddenUserServer)}
	parent := jid("100", types.GroupServer)
	lookup := func(j types.JID) string {
		if j == parent {
			return "Community X"
		}
		return ""
	}
	mk := func(user, name string) *types.GroupInfo {
		g := &types.GroupInfo{JID: jid(user, types.GroupServer)}
		g.Name = name
		return g
	}
	parentInfo := mk("100", "Community X")
	parentInfo.IsParent = true

	sub := mk("101", "Sub")
	sub.LinkedParentJID = parent
	sub.ParticipantCount = 42

	defSub := mk("102", "Announcements")
	defSub.LinkedParentJID = parent
	defSub.IsDefaultSubGroup = true
	defSub.IsAnnounce = true

	lidAdmin := mk("103", "Announce LID admin")
	lidAdmin.IsAnnounce = true
	lidAdmin.Participants = []types.GroupParticipant{
		{JID: jid("1", types.HiddenUserServer)},
		{JID: jid("9999", types.HiddenUserServer), LID: jid("9999", types.HiddenUserServer), IsAdmin: true},
	}

	notAdmin := mk("104", "Plain")
	notAdmin.Participants = []types.GroupParticipant{{JID: jid("381601", types.DefaultUserServer)}}

	orphan := mk("105", "Orphan sub")
	orphan.LinkedParentJID = jid("777", types.GroupServer)

	rows := mapGroups(self, []*types.GroupInfo{parentInfo, sub, defSub, lidAdmin, notAdmin, orphan, nil}, lookup)
	require.Len(t, rows, 5)
	byName := map[string]GroupRow{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	assert.NotContains(t, byName, "Community X")

	s := byName["Sub"]
	require.NotNil(t, s.CommunityName)
	assert.Equal(t, "Community X", *s.CommunityName)
	assert.Equal(t, parent.String(), *s.CommunityJID)
	assert.EqualValues(t, 42, s.ParticipantCount)

	d := byName["Announcements"]
	assert.True(t, d.IsDefaultSub)
	assert.True(t, d.IsAnnounce)
	assert.False(t, d.SelfIsAdmin)

	l := byName["Announce LID admin"]
	assert.True(t, l.SelfIsAdmin)
	assert.True(t, l.IsAnnounce)
	assert.EqualValues(t, 2, l.ParticipantCount)
	assert.Nil(t, l.CommunityName)

	p := byName["Plain"]
	assert.False(t, p.SelfIsAdmin)
	assert.Nil(t, p.CommunityJID)

	o := byName["Orphan sub"]
	assert.NotNil(t, o.CommunityJID)
	assert.Nil(t, o.CommunityName)
}

func TestStatusForEvent(t *testing.T) {
	tests := []struct {
		name       string
		evt        any
		status     string
		detailPart string
		ok         bool
	}{
		{"connected", &events.Connected{}, "connected", "", true},
		{"disconnected", &events.Disconnected{}, "disconnected", "", true},
		{"logged out", &events.LoggedOut{}, "logged_out", "", true},
		{"logged out on connect", &events.LoggedOut{OnConnect: true, Reason: 401}, "logged_out", "401", true},
		{"stream replaced", &events.StreamReplaced{}, "disconnected", "stream replaced", true},
		{"ban", &events.TemporaryBan{Code: 101, Expire: time.Hour}, "banned", "1h0m0s", true},
		{"outdated", &events.ClientOutdated{}, "disconnected", "outdated", true},
		{"keepalive timeout", &events.KeepAliveTimeout{}, "", "", false},
		{"keepalive restored", &events.KeepAliveRestored{}, "", "", false},
		{"other", &events.Receipt{}, "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st, d, ok := statusForEvent(tc.evt)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.status, st)
			assert.Contains(t, d, tc.detailPart)
		})
	}
	assert.Equal(t, "keepalive_timeout", eventMetric(&events.KeepAliveTimeout{}))
	assert.Empty(t, eventMetric(&events.Receipt{}))
}

func TestPairingGuard(t *testing.T) {
	m := &Manager{pairing: map[int64]struct{}{}}
	require.True(t, m.beginPairing(1))
	assert.False(t, m.beginPairing(1))
	assert.True(t, m.beginPairing(2))

	// StartQRPairing rejects before touching the DB while pairing is active.
	_, err := m.StartQRPairing(t.Context(), 1)
	require.ErrorIs(t, err, ErrPairingInProgress)
	_, err = m.StartPhonePairing(t.Context(), 1, "381601234567")
	require.ErrorIs(t, err, ErrPairingInProgress)

	m.endPairing(1)
	assert.True(t, m.beginPairing(1))
}
