package academy

import (
	"path"
	"strings"
)

// ValidateLegacyAssignmentDocument checks bytes with the same format policy as
// live uploads without applying live enrollment/submission eligibility rules.
func ValidateLegacyAssignmentDocument(filename string, body []byte) (string, error) {
	if len(filename) == 0 || len(filename) > maximumAssignmentFilename || path.Base(filename) != filename || strings.Contains(filename, "\\") || len(body) == 0 || int64(len(body)) > MaximumAssignmentFileBytes {
		return "", ErrInvalidModel
	}
	return assignmentUploadType(filename, body)
}

// ValidateLegacyAssignmentDefinitionText reuses live content bounds without
// pretending a historical definition is a newly authored live assignment.
func ValidateLegacyAssignmentDefinitionText(title, instructions string) error {
	if err := validateText("assignment_title", title, true, maximumAssignmentTitle); err != nil {
		return err
	}
	return validateText("assignment_instructions", instructions, true, maximumAssignmentInstructions)
}

// ValidateLegacyAssignmentResultText does not construct a new grade. Missing
// historical feedback is preserved as missing, never filled with invented text.
func ValidateLegacyAssignmentResultText(repository, feedback, comment string) error {
	if err := validateAssignmentRepositoryURL(repository); err != nil {
		return err
	}
	if err := validateText("assignment_feedback", feedback, false, maximumAssignmentFeedback); err != nil {
		return err
	}
	return validateText("assignment_comment", comment, false, maximumAssignmentComment)
}
