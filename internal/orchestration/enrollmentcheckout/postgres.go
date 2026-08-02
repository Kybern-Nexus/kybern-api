package enrollmentcheckout

import (
	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

type Database interface {
	academy.AdministrationDatabase
	billing.PaymentInitializationDatabase
}

func NewPostgreSQLService(db Database, provider billing.PaymentProviderInitializer) (*Service, error) {
	if db == nil || provider == nil {
		return nil, ErrUnavailable
	}
	billingService, err := billing.NewPostgreSQLPaymentInitializationService(db, provider)
	if err != nil {
		return nil, err
	}
	return NewService(
		academy.NewPostgreSQLApplicationEnrollmentStore(db),
		identity.NewUserRepository(db), billingService, utcClock{},
	)
}
