package identity

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxKeyLength         = 128
	maxNameLength        = 160
	maxDescriptionLength = 1000
	maxReasonLength      = 160
)

var (
	ErrInvalidModel                = errors.New("invalid identity model")
	ErrSensitiveValueSerialization = errors.New("sensitive identity value cannot be serialized")
)

type validationError struct {
	field  string
	reason string
}

func (err validationError) Error() string {
	return fmt.Sprintf("%s: %s %s", ErrInvalidModel, err.field, err.reason)
}

func (validationError) Unwrap() error {
	return ErrInvalidModel
}

func invalidField(field string, reason string) error {
	return validationError{field: field, reason: reason}
}

func validateUUID(field string, value string) error {
	if !isCanonicalUUID(value) {
		return invalidField(field, "must be a canonical UUID")
	}
	return nil
}

func isCanonicalUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index := range value {
		switch index {
		case 8, 13, 18, 23:
			if value[index] != '-' {
				return false
			}
		default:
			if !isHex(value[index]) {
				return false
			}
		}
	}
	return true
}

func isHex(value byte) bool {
	return value >= '0' && value <= '9' ||
		value >= 'a' && value <= 'f' ||
		value >= 'A' && value <= 'F'
}

func validateTime(field string, value time.Time) error {
	if value.IsZero() {
		return invalidField(field, "is required")
	}
	return nil
}

func validateTimeline(createdAt time.Time, updatedAt time.Time) error {
	if err := validateTime("created_at", createdAt); err != nil {
		return err
	}
	if err := validateTime("updated_at", updatedAt); err != nil {
		return err
	}
	if updatedAt.Before(createdAt) {
		return invalidField("updated_at", "must not precede created_at")
	}
	return nil
}

func validateKey(field string, value string) error {
	if value == "" {
		return invalidField(field, "is required")
	}
	if len(value) > maxKeyLength {
		return invalidField(field, "is too long")
	}
	if value != strings.ToLower(value) {
		return invalidField(field, "must be lowercase")
	}
	if value[0] < 'a' || value[0] > 'z' {
		return invalidField(field, "must begin with a letter")
	}
	if !strings.Contains(value, ".") {
		return invalidField(field, "must use a namespace")
	}

	previousSeparator := false
	for _, character := range value {
		separator := character == '.' || character == '_' || character == '-'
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

func validateReason(field string, value string) error {
	if strings.TrimSpace(value) == "" {
		return invalidField(field, "is required")
	}
	if value != strings.TrimSpace(value) {
		return invalidField(field, "must not have surrounding whitespace")
	}
	if len(value) > maxReasonLength {
		return invalidField(field, "is too long")
	}
	return nil
}

func validateName(field string, value string) error {
	if strings.TrimSpace(value) == "" {
		return invalidField(field, "is required")
	}
	if value != strings.TrimSpace(value) {
		return invalidField(field, "must not have surrounding whitespace")
	}
	if len(value) > maxNameLength {
		return invalidField(field, "is too long")
	}
	return nil
}

func validateDescription(field string, value string) error {
	if value != strings.TrimSpace(value) {
		return invalidField(field, "must not have surrounding whitespace")
	}
	if len(value) > maxDescriptionLength {
		return invalidField(field, "is too long")
	}
	return nil
}
