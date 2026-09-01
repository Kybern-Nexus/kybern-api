package consulting

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	LeadCreatedEventType       = "consulting.lead.created.v1"
	LeadStatusChangedEventType = "consulting.lead.status_changed.v1"
	leadEventSource            = "kybern-api/consulting"
	PermissionLeadManage       = "consulting.lead.manage"
)

var (
	ErrInvalidLead          = errors.New("invalid Consulting lead")
	ErrInvalidSubmissionKey = errors.New("invalid Consulting submission key")
	ErrIdempotencyConflict  = errors.New("Consulting submission key was already used for different input")
	ErrLeadNotFound         = errors.New("Consulting lead not found")
	ErrForbidden            = errors.New("Consulting operation is forbidden")
	ErrConflict             = errors.New("Consulting lead conflicts with the requested operation")
	ErrConcurrentUpdate     = errors.New("Consulting lead changed since it was read")
	ErrInvalidTransition    = errors.New("invalid Consulting lead lifecycle transition")
	ErrUnavailable          = errors.New("Consulting is unavailable")
)

type LeadID string
type UserID string
type LeadStatusHistoryID string
type LeadAssignmentHistoryID string
type LeadNoteID string
type SubmissionDigest [sha256.Size]byte
type PayloadDigest [sha256.Size]byte

type LeadStatus string

const (
	LeadStatusNew          LeadStatus = "new"
	LeadStatusContacted    LeadStatus = "contacted"
	LeadStatusQualified    LeadStatus = "qualified"
	LeadStatusProposalSent LeadStatus = "proposal_sent"
	LeadStatusWon          LeadStatus = "won"
	LeadStatusLost         LeadStatus = "lost"
	LeadStatusSpam         LeadStatus = "spam"
)

func (status LeadStatus) Valid() bool {
	switch status {
	case LeadStatusNew, LeadStatusContacted, LeadStatusQualified,
		LeadStatusProposalSent, LeadStatusWon, LeadStatusLost, LeadStatusSpam:
		return true
	default:
		return false
	}
}

func (status LeadStatus) Terminal() bool {
	return status == LeadStatusWon || status == LeadStatusLost || status == LeadStatusSpam
}

type Lead struct {
	ID              LeadID
	FirstName       string
	LastName        string
	Email           string
	NormalizedEmail string
	Company         string
	Role            string
	Message         string
	Status          LeadStatus
	AssignedTo      *UserID
	AssignedAt      *time.Time
	ClosedAt        *time.Time
	Submission      SubmissionDigest
	Payload         PayloadDigest
	Version         int64
	SubmittedAt     time.Time
	UpdatedAt       time.Time
}

type LeadStatusHistory struct {
	ID        LeadStatusHistoryID
	LeadID    LeadID
	From      LeadStatus
	To        LeadStatus
	ActorID   UserID
	Reason    string
	CreatedAt time.Time
}

type LeadAssignmentHistory struct {
	ID        LeadAssignmentHistoryID
	LeadID    LeadID
	From      *UserID
	To        *UserID
	ActorID   UserID
	Reason    string
	CreatedAt time.Time
}

type LeadNote struct {
	ID        LeadNoteID
	LeadID    LeadID
	AuthorID  UserID
	Body      string
	CreatedAt time.Time
}

type LeadDetail struct {
	Lead        Lead
	Statuses    []LeadStatusHistory
	Assignments []LeadAssignmentHistory
	Notes       []LeadNote
}

type LeadPage struct {
	Items  []Lead
	Total  int
	Limit  int
	Offset int
}

type LeadFilters struct {
	Status     *LeadStatus
	AssignedTo *UserID
	Limit      int
	Offset     int
}

type AssignLeadInput struct {
	ActorID         UserID
	LeadID          LeadID
	AssignedTo      *UserID
	Reason          string
	ExpectedVersion int64
}

type ChangeLeadStatusInput struct {
	ActorID         UserID
	LeadID          LeadID
	Status          LeadStatus
	Reason          string
	ExpectedVersion int64
}

type AddLeadNoteInput struct {
	ActorID UserID
	LeadID  LeadID
	Body    string
}

type SubmitLeadInput struct {
	FirstName  string
	LastName   string
	Email      string
	Company    string
	Role       string
	Message    string
	Submission SubmissionDigest
}

type SubmitLeadResult struct {
	Lead     Lead
	Replayed bool
}

func ParseSubmissionKey(raw string) (SubmissionDigest, error) {
	var digest SubmissionDigest
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != raw {
		return digest, ErrInvalidSubmissionKey
	}
	return sha256.Sum256(decoded), nil
}

func normalizeLeadInput(input SubmitLeadInput) (SubmitLeadInput, error) {
	if input.Submission == (SubmissionDigest{}) {
		return SubmitLeadInput{}, invalidField("submission", "is required")
	}
	input.FirstName = strings.TrimSpace(input.FirstName)
	input.LastName = strings.TrimSpace(input.LastName)
	input.Email = strings.TrimSpace(input.Email)
	input.Company = strings.TrimSpace(input.Company)
	input.Role = strings.TrimSpace(input.Role)
	input.Message = strings.TrimSpace(input.Message)

	if invalidSingleLine(input.FirstName, 1, 100) {
		return SubmitLeadInput{}, invalidField("first_name", "must contain between 1 and 100 printable characters")
	}
	if invalidSingleLine(input.LastName, 1, 100) {
		return SubmitLeadInput{}, invalidField("last_name", "must contain between 1 and 100 printable characters")
	}
	if input.Company != "" && invalidSingleLine(input.Company, 1, 200) {
		return SubmitLeadInput{}, invalidField("company", "must contain at most 200 printable characters")
	}
	if input.Role != "" && invalidSingleLine(input.Role, 1, 160) {
		return SubmitLeadInput{}, invalidField("role", "must contain at most 160 printable characters")
	}
	messageLength := utf8.RuneCountInString(input.Message)
	if messageLength < 20 || messageLength > 5000 || hasDisallowedControl(input.Message, true) {
		return SubmitLeadInput{}, invalidField("message", "must contain between 20 and 5000 characters")
	}
	if _, err := normalizeEmail(input.Email); err != nil {
		return SubmitLeadInput{}, err
	}
	return input, nil
}

func normalizeEmail(value string) (string, error) {
	if value == "" || len(value) > 254 || hasDisallowedControl(value, false) {
		return "", invalidField("email", "must be a bare valid address")
	}
	address, err := mail.ParseAddress(value)
	if err != nil || address.Address != value {
		return "", invalidField("email", "must be a bare valid address")
	}
	return strings.ToLower(value), nil
}

func invalidSingleLine(value string, minimum, maximum int) bool {
	length := utf8.RuneCountInString(value)
	return length < minimum || length > maximum || hasDisallowedControl(value, false)
}

func hasDisallowedControl(value string, allowLineBreaks bool) bool {
	for _, character := range value {
		if unicode.IsControl(character) && !(allowLineBreaks && (character == '\n' || character == '\r' || character == '\t')) {
			return true
		}
	}
	return false
}

func leadPayloadDigest(input SubmitLeadInput, normalizedEmail string) (PayloadDigest, error) {
	payload, err := json.Marshal(struct {
		FirstName, LastName, NormalizedEmail, Company, Role, Message string
	}{input.FirstName, input.LastName, normalizedEmail, input.Company, input.Role, input.Message})
	if err != nil {
		return PayloadDigest{}, fmt.Errorf("encode Consulting lead fingerprint: %w", err)
	}
	return sha256.Sum256(payload), nil
}

func validateLeadID(value LeadID) error {
	parsed, err := uuid.Parse(string(value))
	if err != nil || parsed.String() != string(value) {
		return invalidField("lead_id", "must be a canonical UUID")
	}
	return nil
}

func validateUserID(field string, value UserID) error {
	parsed, err := uuid.Parse(string(value))
	if err != nil || parsed.String() != string(value) {
		return invalidField(field, "must be a canonical UUID")
	}
	return nil
}

func normalizeReason(value string) (string, error) {
	value = strings.TrimSpace(value)
	if invalidSingleLine(value, 1, 1000) {
		return "", invalidField("reason", "must contain between 1 and 1000 printable characters")
	}
	return value, nil
}

func normalizeNote(value string) (string, error) {
	value = strings.TrimSpace(value)
	if length := utf8.RuneCountInString(value); length < 1 || length > 5000 || hasDisallowedControl(value, true) {
		return "", invalidField("body", "must contain between 1 and 5000 characters")
	}
	return value, nil
}

func leadTransitionAllowed(from, to LeadStatus) bool {
	switch from {
	case LeadStatusNew:
		return to == LeadStatusContacted || to == LeadStatusLost || to == LeadStatusSpam
	case LeadStatusContacted:
		return to == LeadStatusQualified || to == LeadStatusLost || to == LeadStatusSpam
	case LeadStatusQualified:
		return to == LeadStatusProposalSent || to == LeadStatusWon || to == LeadStatusLost || to == LeadStatusSpam
	case LeadStatusProposalSent:
		return to == LeadStatusWon || to == LeadStatusLost
	case LeadStatusLost:
		return to == LeadStatusContacted
	case LeadStatusSpam:
		return to == LeadStatusNew
	default:
		return false
	}
}

func invalidField(name, reason string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalidLead, name, reason)
}
