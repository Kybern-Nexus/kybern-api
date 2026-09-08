package migration

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const MaxLegacyIDAliases = 1000

var (
	ErrInvalidLegacyIDMapping   = errors.New("invalid legacy ID mapping")
	ErrLegacyIDMappingConflict  = errors.New("legacy ID mapping conflict")
	ErrLegacyIDMappingNotFound  = errors.New("legacy ID mapping not found")
	ErrLegacyIDStoreUnavailable = errors.New("legacy ID mapping store unavailable")

	sourceSystemPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	sourceEntityPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	sourceIDPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)
	targetEntityPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
)

type LegacyIDKey struct {
	SourceSystem string
	SourceEntity string
	SourceID     string
	TargetEntity string
}

type LegacyIDTarget struct {
	Entity string
	ID     string
}

type LegacyIDMappingMethod string

const (
	LegacyIDMappingGenerated LegacyIDMappingMethod = "generated"
	LegacyIDMappingAlias     LegacyIDMappingMethod = "alias"
	LegacyIDMappingSynthetic LegacyIDMappingMethod = "synthetic"
)

func (method LegacyIDMappingMethod) Valid() bool {
	switch method {
	case LegacyIDMappingGenerated, LegacyIDMappingAlias, LegacyIDMappingSynthetic:
		return true
	default:
		return false
	}
}

type LegacyIDMappingRequest struct {
	Key            LegacyIDKey
	TargetID       string
	Method         LegacyIDMappingMethod
	CreatedByRunID string
}

type LegacyIDMapping struct {
	ID string
	LegacyIDMappingRequest
	CreatedAt time.Time
}

type LegacyIDResolution struct {
	Mapping  LegacyIDMapping
	Replayed bool
}

func (request LegacyIDMappingRequest) Validate() error {
	if err := request.Key.Validate(); err != nil {
		return err
	}
	if err := validateLegacyUUID("target_id", request.TargetID); err != nil {
		return err
	}
	if !request.Method.Valid() {
		return invalidLegacyIDField("mapping_method", "is unsupported")
	}
	return validateLegacyUUID("created_by_run_id", request.CreatedByRunID)
}

func (key LegacyIDKey) Validate() error {
	switch {
	case !boundedPattern(key.SourceSystem, 100, sourceSystemPattern):
		return invalidLegacyIDField("source_system", "must be a bounded lowercase identifier")
	case !boundedPattern(key.SourceEntity, 100, sourceEntityPattern):
		return invalidLegacyIDField("source_entity_type", "must be a bounded lowercase identifier")
	case !boundedPattern(key.SourceID, 255, sourceIDPattern):
		return invalidLegacyIDField("source_id", "must be a bounded opaque identifier without personal data")
	case !boundedPattern(key.TargetEntity, 160, targetEntityPattern):
		return invalidLegacyIDField("target_entity_type", "must be a bounded schema-qualified identifier")
	default:
		return nil
	}
}

func (target LegacyIDTarget) Validate() error {
	if !boundedPattern(target.Entity, 160, targetEntityPattern) {
		return invalidLegacyIDField("target_entity_type", "must be a bounded schema-qualified identifier")
	}
	return validateLegacyUUID("target_id", target.ID)
}

func boundedPattern(value string, maximum int, pattern *regexp.Regexp) bool {
	return value != "" && len(value) <= maximum && strings.TrimSpace(value) == value && pattern.MatchString(value)
}

func validateLegacyUUID(field string, value string) error {
	parsed, err := uuid.Parse(value)
	if err != nil || parsed == uuid.Nil || parsed.String() != value {
		return invalidLegacyIDField(field, "must be a canonical non-zero UUID")
	}
	return nil
}

func invalidLegacyIDField(field string, reason string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalidLegacyIDMapping, field, reason)
}
