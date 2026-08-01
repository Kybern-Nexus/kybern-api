package identity

import (
	"context"
	"errors"
	"fmt"
)

const StudentRoleKey = "academy.student"

var (
	ErrStudentProvisioningUnavailable = errors.New("identity student provisioning is unavailable")
	ErrStudentSubjectNotActive        = errors.New("identity student subject is not active")
)

type ProvisionStudentInput struct {
	UserID      UserID
	CausationID string
}

type StudentProvisioning struct {
	User       User
	Role       Role
	Assignment RoleAssignment
	Created    bool
}

type StudentProvisioningStore interface {
	ProvisionStudent(
		context.Context,
		RoleAssignment,
		string,
	) (StudentProvisioning, error)
}

type StudentProvisioningService struct {
	store StudentProvisioningStore
	ids   IdentityIDGenerator
	clock AuthenticationClock
}

func NewStudentProvisioningService(
	store StudentProvisioningStore,
	ids IdentityIDGenerator,
	clock AuthenticationClock,
) (*StudentProvisioningService, error) {
	service := &StudentProvisioningService{store: store, ids: ids, clock: clock}
	if err := service.available(); err != nil {
		return nil, err
	}
	return service, nil
}

func NewPostgreSQLStudentProvisioningService(
	db SessionDatabase,
) (*StudentProvisioningService, error) {
	if db == nil {
		return nil, ErrStudentProvisioningUnavailable
	}
	return NewStudentProvisioningService(
		&PostgreSQLStudentProvisioningStore{db: db},
		randomIdentityIDGenerator{},
		utcAuthenticationClock{},
	)
}

func (service *StudentProvisioningService) ProvisionStudent(
	ctx context.Context,
	input ProvisionStudentInput,
) (StudentProvisioning, error) {
	if err := service.available(); err != nil {
		return StudentProvisioning{}, err
	}
	if err := validateUserID(input.UserID); err != nil {
		return StudentProvisioning{}, err
	}
	if !isCanonicalUUID(input.CausationID) {
		return StudentProvisioning{}, invalidField("causation_id", "must be a canonical UUID")
	}
	assignmentID, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(assignmentID) {
		return StudentProvisioning{}, fmt.Errorf(
			"%w: generate role assignment ID", ErrStudentProvisioningUnavailable,
		)
	}
	grantedAt := service.clock.Now().UTC()
	if grantedAt.IsZero() {
		return StudentProvisioning{}, ErrStudentProvisioningUnavailable
	}
	provisioning, err := service.store.ProvisionStudent(
		ctx,
		RoleAssignment{
			ID: RoleAssignmentID(assignmentID), UserID: input.UserID,
			GrantedAt: grantedAt,
		},
		input.CausationID,
	)
	if err != nil {
		if errors.Is(err, ErrStudentSubjectNotActive) {
			return StudentProvisioning{}, err
		}
		return StudentProvisioning{}, fmt.Errorf(
			"%w: provision student: %w", ErrStudentProvisioningUnavailable, err,
		)
	}
	return provisioning, nil
}

func (service *StudentProvisioningService) available() error {
	if service == nil || service.store == nil || service.ids == nil || service.clock == nil {
		return ErrStudentProvisioningUnavailable
	}
	return nil
}
