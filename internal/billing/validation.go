package billing

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxCodeLength              = 64
	maxExternalReferenceLength = 128
	maxReceiptNumberLength     = 64
	maxReasonLength            = 500
)

var (
	ErrInvalidModel      = errors.New("invalid billing model")
	ErrInvalidTransition = errors.New("invalid billing lifecycle transition")
)

type validationError struct {
	field  string
	reason string
}

func (err validationError) Error() string {
	return fmt.Sprintf("%s: %s %s", ErrInvalidModel, err.field, err.reason)
}

func (validationError) Unwrap() error { return ErrInvalidModel }

type transitionError struct {
	model string
	from  string
	to    string
}

func (err transitionError) Error() string {
	return fmt.Sprintf("%s: %s cannot move from %q to %q", ErrInvalidTransition, err.model, err.from, err.to)
}

func (transitionError) Unwrap() error { return ErrInvalidTransition }

func invalidField(field string, reason string) error {
	return validationError{field: field, reason: reason}
}

func invalidTransition(model string, from fmt.Stringer, to fmt.Stringer) error {
	return transitionError{model: model, from: from.String(), to: to.String()}
}

func validateUUID(field string, value string) error {
	if len(value) != 36 {
		return invalidField(field, "must be a canonical UUID")
	}
	for index := range value {
		switch index {
		case 8, 13, 18, 23:
			if value[index] != '-' {
				return invalidField(field, "must be a canonical UUID")
			}
		default:
			if !isLowerHex(value[index]) {
				return invalidField(field, "must be a canonical UUID")
			}
		}
	}
	return nil
}

func isLowerHex(value byte) bool {
	return value >= '0' && value <= '9' || value >= 'a' && value <= 'f'
}

func validateTimeline(createdAt time.Time, updatedAt time.Time) error {
	if createdAt.IsZero() {
		return invalidField("created_at", "is required")
	}
	if updatedAt.IsZero() {
		return invalidField("updated_at", "is required")
	}
	if updatedAt.Before(createdAt) {
		return invalidField("updated_at", "must not precede created_at")
	}
	return nil
}

func validateWithinTimeline(field string, value time.Time, createdAt time.Time, updatedAt time.Time) error {
	if value.IsZero() {
		return invalidField(field, "is required")
	}
	if value.Before(createdAt) || value.After(updatedAt) {
		return invalidField(field, "must be within the model timeline")
	}
	return nil
}

func validateOptionalWithinTimeline(field string, value *time.Time, createdAt time.Time, updatedAt time.Time) error {
	if value == nil {
		return nil
	}
	return validateWithinTimeline(field, *value, createdAt, updatedAt)
}

func validateMutationTime(at time.Time, updatedAt time.Time) error {
	if at.IsZero() {
		return invalidField("transition_at", "is required")
	}
	if at.Before(updatedAt) {
		return invalidField("transition_at", "must not precede updated_at")
	}
	return nil
}

func validateCode(field string, value string) error {
	if value == "" {
		return invalidField(field, "is required")
	}
	if len(value) > maxCodeLength {
		return invalidField(field, "is too long")
	}
	if value != strings.ToLower(value) {
		return invalidField(field, "must be lowercase")
	}
	if value[0] < 'a' || value[0] > 'z' {
		return invalidField(field, "must begin with a letter")
	}
	previousSeparator := false
	for _, character := range value {
		separator := character == '-' || character == '_'
		if separator {
			if previousSeparator {
				return invalidField(field, "contains adjacent separators")
			}
			previousSeparator = true
			continue
		}
		if character < 'a' || character > 'z' {
			if character < '0' || character > '9' {
				return invalidField(field, "contains an unsupported character")
			}
		}
		previousSeparator = false
	}
	if previousSeparator {
		return invalidField(field, "must not end with a separator")
	}
	return nil
}

func validateText(field string, value string, required bool, maximum int) error {
	trimmed := strings.TrimSpace(value)
	if required && trimmed == "" {
		return invalidField(field, "is required")
	}
	if value != trimmed {
		return invalidField(field, "must not have surrounding whitespace")
	}
	if len(value) > maximum {
		return invalidField(field, "is too long")
	}
	return nil
}

func validateExternalReference(field string, value string) error {
	if err := validateText(field, value, true, maxExternalReferenceLength); err != nil {
		return err
	}
	for index := range value {
		if value[index] < 33 || value[index] > 126 {
			return invalidField(field, "must contain visible ASCII characters only")
		}
	}
	return nil
}

func validateReceiptNumber(value string) error {
	if len(value) < 8 || len(value) > maxReceiptNumberLength {
		return invalidField("receipt_number", "must be between 8 and 64 characters")
	}
	for _, character := range value {
		if character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-' {
			continue
		}
		return invalidField("receipt_number", "must contain uppercase letters, digits, and hyphens only")
	}
	if value[0] == '-' || value[len(value)-1] == '-' || strings.Contains(value, "--") {
		return invalidField("receipt_number", "must use single internal hyphens")
	}
	return nil
}
