package consultingnotification

import (
	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
)

func NewPostgreSQLHandler(
	db consulting.Database,
	sender notification.Sender,
	recipient string,
) (*Handler, error) {
	if db == nil {
		return nil, ErrNotificationUnavailable
	}
	return NewHandler(consulting.NewPostgreSQLAdministrationStore(db), sender, recipient)
}
