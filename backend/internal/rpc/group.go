package rpc

import (
	"context"
	"strings"

	"github.com/dusansimic/223/backend/internal/auth"
	"github.com/dusansimic/223/backend/internal/db/sqlc"
	wv1 "github.com/dusansimic/223/backend/internal/gen/s223/v1"
	"github.com/dusansimic/223/backend/internal/gen/s223/v1/s223v1connect"
)

// GroupService implements s223.v1.GroupService.
type GroupService struct{ q *sqlc.Queries }

var _ s223v1connect.GroupServiceHandler = (*GroupService)(nil)

// NewGroupService creates the service.
func NewGroupService(q *sqlc.Queries) *GroupService { return &GroupService{q: q} }

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// canSend reports whether messages can be sent to a group: announce-only
// groups require admin rights.
func canSend(isAnnounce, selfIsAdmin bool) bool { return !isAnnounce || selfIsAdmin }

// SearchGroups searches the caller's joined groups by name or community name.
func (s *GroupService) SearchGroups(ctx context.Context, req *wv1.SearchGroupsRequest) (*wv1.SearchGroupsResponse, error) {
	user := auth.MustUser(ctx)
	acc, err := s.q.GetAccountByUser(ctx, user.ID)
	if isNoRows(err) {
		return &wv1.SearchGroupsResponse{}, nil
	}
	if err != nil {
		return nil, internalErr(err)
	}
	rows, err := s.q.SearchGroups(ctx, sqlc.SearchGroupsParams{
		Q: likeEscaper.Replace(strings.TrimSpace(req.GetQuery())), AccountID: acc.ID, UserID: user.ID, Lim: req.GetLimit(),
	})
	if err != nil {
		return nil, internalErr(err)
	}
	out := make([]*wv1.Group, 0, len(rows))
	for _, r := range rows {
		g := &wv1.Group{
			Jid: r.Jid, Name: r.Name, CommunityJid: deref(r.CommunityJid), CommunityName: deref(r.CommunityName),
			IsAnnounce: r.IsAnnounce, SelfIsAdmin: r.SelfIsAdmin, CanSend: canSend(r.IsAnnounce, r.SelfIsAdmin),
		}
		if r.ParticipantCount != nil {
			g.ParticipantCount = *r.ParticipantCount
		}
		out = append(out, g)
	}
	return &wv1.SearchGroupsResponse{Groups: out}, nil
}
