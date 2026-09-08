package migration

import (
	"errors"
	"strings"
	"testing"
)

func TestLegacyIDMappingRequestValidation(t *testing.T) {
	valid := LegacyIDMappingRequest{
		Key: LegacyIDKey{
			SourceSystem: "kybern_v1",
			SourceEntity: "cohort_applications",
			SourceID:     "42",
			TargetEntity: "academy.applications",
		},
		TargetID:       "11111111-1111-4111-8111-111111111111",
		Method:         LegacyIDMappingGenerated,
		CreatedByRunID: "22222222-2222-4222-8222-222222222222",
	}

	tests := []struct {
		name   string
		field  string
		mutate func(*LegacyIDMappingRequest)
	}{
		{"source system", "source_system", func(value *LegacyIDMappingRequest) { value.Key.SourceSystem = "Kybern V1" }},
		{"source entity", "source_entity_type", func(value *LegacyIDMappingRequest) { value.Key.SourceEntity = "applications.email" }},
		{"source ID personal data", "source_id", func(value *LegacyIDMappingRequest) { value.Key.SourceID = "learner@example.com" }},
		{"source ID too long", "source_id", func(value *LegacyIDMappingRequest) { value.Key.SourceID = strings.Repeat("a", 256) }},
		{"target entity", "target_entity_type", func(value *LegacyIDMappingRequest) { value.Key.TargetEntity = "applications" }},
		{"target ID", "target_id", func(value *LegacyIDMappingRequest) { value.TargetID = "00000000-0000-0000-0000-000000000000" }},
		{"mapping method", "mapping_method", func(value *LegacyIDMappingRequest) { value.Method = "copied" }},
		{"run ID", "created_by_run_id", func(value *LegacyIDMappingRequest) { value.CreatedByRunID = "NOT-A-UUID" }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := valid
			test.mutate(&request)
			err := request.Validate()
			if !errors.Is(err, ErrInvalidLegacyIDMapping) {
				t.Fatalf("Validate() error = %v, want ErrInvalidLegacyIDMapping", err)
			}
			if !strings.Contains(err.Error(), test.field) {
				t.Errorf("Validate() error = %q, want field %q", err, test.field)
			}
		})
	}
}

func TestLegacyIDMappingMethods(t *testing.T) {
	for _, method := range []LegacyIDMappingMethod{
		LegacyIDMappingGenerated,
		LegacyIDMappingAlias,
		LegacyIDMappingSynthetic,
	} {
		if !method.Valid() {
			t.Errorf("method %q should be valid", method)
		}
	}
	if LegacyIDMappingMethod("preserved").Valid() {
		t.Error("preserved source UUID method must not be valid")
	}
}

func TestLegacyIDRepositoryRequiresDatabase(t *testing.T) {
	repository := NewLegacyIDRepository(nil)
	if _, err := repository.Resolve(t.Context(), LegacyIDMappingRequest{}); !errors.Is(err, ErrLegacyIDStoreUnavailable) {
		t.Errorf("Resolve() error = %v, want ErrLegacyIDStoreUnavailable", err)
	}
	if _, err := repository.Lookup(t.Context(), LegacyIDKey{}); !errors.Is(err, ErrLegacyIDStoreUnavailable) {
		t.Errorf("Lookup() error = %v, want ErrLegacyIDStoreUnavailable", err)
	}
	if _, err := repository.MappingsForTarget(t.Context(), LegacyIDTarget{}, 1); !errors.Is(err, ErrLegacyIDStoreUnavailable) {
		t.Errorf("MappingsForTarget() error = %v, want ErrLegacyIDStoreUnavailable", err)
	}
}
