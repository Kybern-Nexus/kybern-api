package academy

import "time"

type SeatReservationStatus string

const (
	SeatReservationStatusHeld      SeatReservationStatus = "held"
	SeatReservationStatusConfirmed SeatReservationStatus = "confirmed"
	SeatReservationStatusExpired   SeatReservationStatus = "expired"
	SeatReservationStatusReleased  SeatReservationStatus = "released"
)

func (status SeatReservationStatus) String() string { return string(status) }

func (status SeatReservationStatus) valid() bool {
	switch status {
	case SeatReservationStatusHeld, SeatReservationStatusConfirmed,
		SeatReservationStatusExpired, SeatReservationStatusReleased:
		return true
	default:
		return false
	}
}

type SeatReservation struct {
	ID             SeatReservationID
	ApplicationID  ApplicationID
	CohortID       CohortID
	CourseID       CourseID
	UserID         UserID
	Status         SeatReservationStatus
	ReservedAt     time.Time
	ExpiresAt      time.Time
	ConfirmedAt    *time.Time
	ExpiredAt      *time.Time
	ReleasedAt     *time.Time
	BillingEventID *BillingEventID
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func NewSeatReservation(
	id SeatReservationID,
	application Application,
	reservedAt time.Time,
	expiresAt time.Time,
) (SeatReservation, error) {
	if err := application.Validate(); err != nil {
		return SeatReservation{}, err
	}
	if application.Status != ApplicationStatusPaymentPending {
		return SeatReservation{}, invalidField("application_status", "must await payment")
	}
	reservation := SeatReservation{
		ID: id, ApplicationID: application.ID, CohortID: application.CohortID,
		CourseID: application.CourseID, UserID: application.ApplicantUserID,
		Status:     SeatReservationStatusHeld,
		ReservedAt: reservedAt, ExpiresAt: expiresAt,
		CreatedAt: reservedAt, UpdatedAt: reservedAt,
	}
	if err := reservation.Validate(); err != nil {
		return SeatReservation{}, err
	}
	return reservation, nil
}

func (reservation SeatReservation) Validate() error {
	if err := validateSeatReservationID(reservation.ID); err != nil {
		return err
	}
	if err := validateApplicationID(reservation.ApplicationID); err != nil {
		return err
	}
	if err := validateCohortID(reservation.CohortID); err != nil {
		return err
	}
	if err := validateCourseID(reservation.CourseID); err != nil {
		return err
	}
	if err := validateUserID("user_id", reservation.UserID); err != nil {
		return err
	}
	if !reservation.Status.valid() {
		return invalidField("seat_reservation_status", "is unsupported")
	}
	if err := validateTimeline(reservation.CreatedAt, reservation.UpdatedAt); err != nil {
		return err
	}
	if !reservation.ReservedAt.Equal(reservation.CreatedAt) {
		return invalidField("reserved_at", "must equal created_at")
	}
	if !reservation.ExpiresAt.After(reservation.ReservedAt) {
		return invalidField("expires_at", "must follow reserved_at")
	}
	for _, timestamp := range []struct {
		field string
		value *time.Time
	}{
		{"confirmed_at", reservation.ConfirmedAt}, {"expired_at", reservation.ExpiredAt}, {"released_at", reservation.ReleasedAt},
	} {
		if err := validateOptionalWithinTimeline(timestamp.field, timestamp.value, reservation.CreatedAt, reservation.UpdatedAt); err != nil {
			return err
		}
	}
	if reservation.BillingEventID != nil {
		if err := validateBillingEventID(*reservation.BillingEventID); err != nil {
			return err
		}
	}
	switch reservation.Status {
	case SeatReservationStatusHeld:
		if reservation.ConfirmedAt != nil || reservation.ExpiredAt != nil || reservation.ReleasedAt != nil || reservation.BillingEventID != nil {
			return invalidField("seat_reservation_status", "conflicts with lifecycle fields")
		}
	case SeatReservationStatusConfirmed:
		if reservation.ConfirmedAt == nil || reservation.BillingEventID == nil || reservation.ExpiredAt != nil || reservation.ReleasedAt != nil {
			return invalidField("seat_reservation_status", "conflicts with confirmation fields")
		}
	case SeatReservationStatusExpired:
		if reservation.ExpiredAt == nil || reservation.ConfirmedAt != nil || reservation.ReleasedAt != nil || reservation.BillingEventID != nil || reservation.ExpiredAt.Before(reservation.ExpiresAt) {
			return invalidField("seat_reservation_status", "conflicts with expiration fields")
		}
	case SeatReservationStatusReleased:
		if reservation.ReleasedAt == nil || reservation.ConfirmedAt != nil || reservation.ExpiredAt != nil || reservation.BillingEventID != nil {
			return invalidField("seat_reservation_status", "conflicts with release fields")
		}
	}
	return nil
}

func (reservation *SeatReservation) Confirm(eventID BillingEventID, at time.Time) error {
	if reservation == nil {
		return invalidField("seat_reservation", "is required")
	}
	if err := reservation.Validate(); err != nil {
		return err
	}
	if reservation.Status != SeatReservationStatusHeld {
		return invalidTransition("seat_reservation", reservation.Status, SeatReservationStatusConfirmed)
	}
	if !at.Before(reservation.ExpiresAt) {
		return invalidField("confirmed_at", "must precede reservation expiry")
	}
	if err := validateMutationTime(at, reservation.UpdatedAt); err != nil {
		return err
	}
	if err := validateBillingEventID(eventID); err != nil {
		return err
	}
	candidate := *reservation
	candidate.Status = SeatReservationStatusConfirmed
	candidate.ConfirmedAt = &at
	candidate.BillingEventID = &eventID
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*reservation = candidate
	return nil
}

func (reservation *SeatReservation) Expire(at time.Time) error {
	return reservation.finish(SeatReservationStatusExpired, at)
}

func (reservation *SeatReservation) Release(at time.Time) error {
	return reservation.finish(SeatReservationStatusReleased, at)
}

func (reservation *SeatReservation) finish(next SeatReservationStatus, at time.Time) error {
	if reservation == nil {
		return invalidField("seat_reservation", "is required")
	}
	if err := reservation.Validate(); err != nil {
		return err
	}
	if reservation.Status != SeatReservationStatusHeld || (next != SeatReservationStatusExpired && next != SeatReservationStatusReleased) {
		return invalidTransition("seat_reservation", reservation.Status, next)
	}
	if err := validateMutationTime(at, reservation.UpdatedAt); err != nil {
		return err
	}
	if next == SeatReservationStatusExpired && at.Before(reservation.ExpiresAt) {
		return invalidField("expired_at", "must not precede expires_at")
	}
	candidate := *reservation
	candidate.Status = next
	if next == SeatReservationStatusExpired {
		candidate.ExpiredAt = &at
	} else {
		candidate.ReleasedAt = &at
	}
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*reservation = candidate
	return nil
}
