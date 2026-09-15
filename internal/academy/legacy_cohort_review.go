package academy

import "strings"

// ValidateLegacyCohortName applies the live cohort name bounds after the
// migration contract's trim rule. It does not invent missing cohort fields.
func ValidateLegacyCohortName(name string) error {
	return validateText("cohort_name", strings.TrimSpace(name), true, maxNameLength)
}
