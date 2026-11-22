package wa

import (
	"fmt"

	"go.mau.fi/whatsmeow/types/events"

	"github.com/dusan/wasched/backend/internal/db/sqlc"
	"github.com/dusan/wasched/backend/internal/metrics"
)

// statusForEvent maps a whatsmeow event to the account status it implies.
// ok is false when the event does not change the status.
func statusForEvent(evt any) (status, detail string, ok bool) {
	switch e := evt.(type) {
	case *events.Connected:
		return string(sqlc.WaStatusConnected), "", true
	case *events.Disconnected:
		return string(sqlc.WaStatusDisconnected), "", true
	case *events.LoggedOut:
		if e.OnConnect {
			return string(sqlc.WaStatusLoggedOut), fmt.Sprintf("logged out (reason %d)", int(e.Reason)), true
		}
		return string(sqlc.WaStatusLoggedOut), "", true
	case *events.StreamReplaced:
		return string(sqlc.WaStatusDisconnected), detailStreamReplaced, true
	case *events.TemporaryBan:
		return string(sqlc.WaStatusBanned), e.String(), true
	case *events.ClientOutdated:
		return string(sqlc.WaStatusDisconnected), "client outdated: update whatsmeow", true
	default:
		return "", "", false
	}
}

const detailStreamReplaced = "stream replaced: another session is using this device"

// eventMetric returns the wasched_wa_events_total label for evt, or "".
func eventMetric(evt any) string {
	switch evt.(type) {
	case *events.Connected:
		return metrics.EventConnected
	case *events.Disconnected:
		return metrics.EventDisconnected
	case *events.LoggedOut:
		return metrics.EventLoggedOut
	case *events.StreamReplaced:
		return metrics.EventStreamReplaced
	case *events.TemporaryBan:
		return metrics.EventTemporaryBan
	case *events.ClientOutdated:
		return metrics.EventClientOutdated
	case *events.KeepAliveTimeout:
		return metrics.EventKeepaliveTimeout
	default:
		return ""
	}
}
