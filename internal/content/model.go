package content

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const PermissionManage = "content.manage"

var (
	ErrInvalidModel      = errors.New("invalid Content model")
	ErrForbidden         = errors.New("Content operation is forbidden")
	ErrUnavailable       = errors.New("Content is unavailable")
	ErrProfileNotFound   = errors.New("public profile not found")
	ErrProjectNotFound   = errors.New("Content project not found")
	ErrProjectSlugExists = errors.New("Content project slug already exists")
	ErrConflict          = errors.New("Content state conflicts with the operation")
	ErrConcurrentUpdate  = errors.New("Content record changed or no longer exists")
)

type UserID string
type ProfileID string
type ExperienceID string
type EducationID string
type CertificationID string
type SkillID string
type ProjectID string

type ProjectStatus string

const (
	ProjectStatusDraft       ProjectStatus = "draft"
	ProjectStatusPublished   ProjectStatus = "published"
	ProjectStatusUnpublished ProjectStatus = "unpublished"
)

func (status ProjectStatus) Valid() bool {
	return status == ProjectStatusDraft || status == ProjectStatusPublished || status == ProjectStatusUnpublished
}

type Experience struct {
	ID           ExperienceID
	ProfileID    ProfileID
	Position     int
	Role         string
	Company      string
	StartedOn    time.Time
	EndedOn      *time.Time
	IsCurrent    bool
	WorkType     string
	LocationType string
	Location     string
	Description  string
}

type Education struct {
	ID          EducationID
	ProfileID   ProfileID
	Position    int
	Degree      string
	Institution string
	StartedOn   time.Time
	EndedOn     *time.Time
	ProgramType string
}

type Certification struct {
	ID         CertificationID
	ProfileID  ProfileID
	Position   int
	Name       string
	IssuedYear int
}

type Skill struct {
	ID        SkillID
	ProfileID ProfileID
	Position  int
	Name      string
}

type Profile struct {
	ID             ProfileID
	Bio            string
	AvatarURL      string
	PublicEmail    string
	Phone          string
	WhatsAppNumber string
	Location       string
	GitHubURL      string
	LinkedInURL    string
	TwitterURL     string
	Experiences    []Experience
	Education      []Education
	Certifications []Certification
	Skills         []Skill
	CreatedBy      UserID
	UpdatedBy      UserID
	Version        int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type ExperienceDraft struct {
	Role, Company, WorkType, LocationType, Location, Description string
	StartedOn                                                    time.Time
	EndedOn                                                      *time.Time
	IsCurrent                                                    bool
}

type EducationDraft struct {
	Degree, Institution, ProgramType string
	StartedOn                        time.Time
	EndedOn                          *time.Time
}

type CertificationDraft struct {
	Name       string
	IssuedYear int
}

type ProfileDraft struct {
	Bio, AvatarURL, PublicEmail, Phone, WhatsAppNumber, Location string
	GitHubURL, LinkedInURL, TwitterURL                           string
	Experiences                                                  []ExperienceDraft
	Education                                                    []EducationDraft
	Certifications                                               []CertificationDraft
	Skills                                                       []string
}

type ReplaceProfileInput struct {
	ActorID         UserID
	ExpectedVersion int64
	Draft           ProfileDraft
}

type Project struct {
	ID            ProjectID     `json:"id"`
	Slug          string        `json:"slug"`
	Title         string        `json:"title"`
	Summary       string        `json:"summary"`
	Description   string        `json:"description"`
	Tags          []string      `json:"tags"`
	RepositoryURL string        `json:"repository_url"`
	CaseStudyURL  string        `json:"case_study_url"`
	LiveURL       string        `json:"live_url"`
	CoverImageURL string        `json:"cover_image_url"`
	DisplayOrder  int           `json:"display_order"`
	Featured      bool          `json:"featured"`
	Status        ProjectStatus `json:"status"`
	CreatedBy     UserID        `json:"created_by_user_id"`
	UpdatedBy     UserID        `json:"updated_by_user_id"`
	Version       int64         `json:"version"`
	PublishedAt   *time.Time    `json:"published_at"`
	UnpublishedAt *time.Time    `json:"unpublished_at"`
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
}

type ProjectDraft struct {
	Slug, Title, Summary, Description                   string
	Tags                                                []string
	RepositoryURL, CaseStudyURL, LiveURL, CoverImageURL string
	DisplayOrder                                        int
	Featured                                            bool
}

type CreateProjectInput struct {
	ActorID UserID
	Draft   ProjectDraft
}

type UpdateProjectInput struct {
	ActorID         UserID
	ProjectID       ProjectID
	ExpectedVersion int64
	Draft           ProjectDraft
}

type ProjectMutationInput struct {
	ActorID         UserID
	ProjectID       ProjectID
	ExpectedVersion int64
}

type ProjectPage struct {
	Items  []Project
	Total  int
	Limit  int
	Offset int
}

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func validateUserID(value UserID) error       { return validateUUID("actor_id", string(value)) }
func validateProfileID(value ProfileID) error { return validateUUID("profile_id", string(value)) }
func validateProjectID(value ProjectID) error { return validateUUID("project_id", string(value)) }

func validateUUID(field, value string) error {
	parsed, err := uuid.Parse(value)
	if err != nil || parsed.String() != value {
		return invalidField(field, "must be a canonical UUID")
	}
	return nil
}

func validateVersion(value int64, allowZero bool) error {
	if value < 0 || (!allowZero && value == 0) {
		return invalidField("expected_version", "must be greater than zero")
	}
	return nil
}

func validateProfileDraft(value ProfileDraft) error {
	value.Bio = strings.TrimSpace(value.Bio)
	if len(value.Bio) < 1 || len(value.Bio) > 10000 {
		return invalidField("bio", "must contain between 1 and 10000 characters")
	}
	if err := validateOptionalURL("avatar_url", value.AvatarURL); err != nil {
		return err
	}
	if value.PublicEmail != "" {
		address, err := mail.ParseAddress(value.PublicEmail)
		if err != nil || address.Address != value.PublicEmail || strings.ToLower(value.PublicEmail) != value.PublicEmail {
			return invalidField("public_email", "must be a lower-case email address")
		}
	}
	if err := validatePhone("phone", value.Phone); err != nil {
		return err
	}
	if err := validatePhone("whatsapp_number", value.WhatsAppNumber); err != nil {
		return err
	}
	if len(value.Location) > 255 {
		return invalidField("location", "must not exceed 255 characters")
	}
	for field, raw := range map[string]string{"github_url": value.GitHubURL, "linkedin_url": value.LinkedInURL, "twitter_url": value.TwitterURL} {
		if err := validateOptionalURL(field, raw); err != nil {
			return err
		}
	}
	if len(value.Experiences) > 50 || len(value.Education) > 30 || len(value.Certifications) > 100 || len(value.Skills) > 100 {
		return invalidField("profile_sections", "contain too many entries")
	}
	for index, item := range value.Experiences {
		if err := validateExperienceDraft(index, item); err != nil {
			return err
		}
	}
	for index, item := range value.Education {
		if err := validateEducationDraft(index, item); err != nil {
			return err
		}
	}
	for index, item := range value.Certifications {
		if textInvalid(item.Name, 1, 200) || item.IssuedYear < 1900 || item.IssuedYear > 2200 {
			return invalidField(fmt.Sprintf("certifications[%d]", index), "contains invalid content")
		}
	}
	seenSkills := map[string]struct{}{}
	for index, skill := range value.Skills {
		if textInvalid(skill, 1, 100) {
			return invalidField(fmt.Sprintf("skills[%d]", index), "must contain between 1 and 100 trimmed characters")
		}
		key := strings.ToLower(skill)
		if _, exists := seenSkills[key]; exists {
			return invalidField("skills", "must not contain duplicates")
		}
		seenSkills[key] = struct{}{}
	}
	return nil
}

func validateExperienceDraft(index int, value ExperienceDraft) error {
	if textInvalid(value.Role, 1, 160) || textInvalid(value.Company, 1, 160) || textInvalid(value.WorkType, 0, 80) || textInvalid(value.LocationType, 0, 80) || textInvalid(value.Location, 0, 160) || textInvalid(value.Description, 0, 5000) || value.StartedOn.IsZero() {
		return invalidField(fmt.Sprintf("experiences[%d]", index), "contains invalid content")
	}
	if value.IsCurrent != (value.EndedOn == nil) || value.EndedOn != nil && value.EndedOn.Before(value.StartedOn) {
		return invalidField(fmt.Sprintf("experiences[%d].ended_on", index), "is inconsistent with the current role state")
	}
	return nil
}

func validateEducationDraft(index int, value EducationDraft) error {
	if textInvalid(value.Degree, 1, 200) || textInvalid(value.Institution, 1, 200) || textInvalid(value.ProgramType, 0, 100) || value.StartedOn.IsZero() || value.EndedOn != nil && value.EndedOn.Before(value.StartedOn) {
		return invalidField(fmt.Sprintf("education[%d]", index), "contains invalid content")
	}
	return nil
}

func validateProjectDraft(value ProjectDraft) error {
	if !slugPattern.MatchString(value.Slug) || len(value.Slug) < 2 || len(value.Slug) > 160 {
		return invalidField("slug", "must be a lower-case hyphenated slug between 2 and 160 characters")
	}
	if textInvalid(value.Title, 1, 200) || textInvalid(value.Summary, 1, 500) || textInvalid(value.Description, 1, 30000) {
		return invalidField("project_content", "contains invalid text")
	}
	if len(value.Tags) < 1 || len(value.Tags) > 20 {
		return invalidField("tags", "must contain between 1 and 20 entries")
	}
	seen := map[string]struct{}{}
	for index, tag := range value.Tags {
		if textInvalid(tag, 1, 64) {
			return invalidField(fmt.Sprintf("tags[%d]", index), "must contain between 1 and 64 trimmed characters")
		}
		key := strings.ToLower(tag)
		if _, exists := seen[key]; exists {
			return invalidField("tags", "must not contain duplicates")
		}
		seen[key] = struct{}{}
	}
	for field, raw := range map[string]string{"repository_url": value.RepositoryURL, "case_study_url": value.CaseStudyURL, "live_url": value.LiveURL, "cover_image_url": value.CoverImageURL} {
		if err := validateOptionalURL(field, raw); err != nil {
			return err
		}
	}
	if value.DisplayOrder < 0 || value.DisplayOrder > 1_000_000 {
		return invalidField("display_order", "must be between 0 and 1000000")
	}
	return nil
}

func validateOptionalURL(field, raw string) error {
	if raw == "" {
		return nil
	}
	if strings.TrimSpace(raw) != raw || len(raw) > 2048 {
		return invalidField(field, "must be a trimmed URL no longer than 2048 characters")
	}
	parsed, err := url.ParseRequestURI(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return invalidField(field, "must be an HTTPS URL without user information")
	}
	return nil
}

func validatePhone(field, value string) error {
	if strings.TrimSpace(value) != value || len(value) > 50 {
		return invalidField(field, "must be trimmed and no longer than 50 characters")
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9' || strings.ContainsRune("+()- ", character)) {
			return invalidField(field, "contains unsupported characters")
		}
	}
	return nil
}

func textInvalid(value string, minimum, maximum int) bool {
	length := len(value)
	return strings.TrimSpace(value) != value || length < minimum || length > maximum
}

func validatePage(limit, offset int) error {
	if limit < 1 || limit > 100 || offset < 0 || offset > 1_000_000 {
		return invalidField("pagination", "is outside the supported bounds")
	}
	return nil
}

func invalidField(field, reason string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalidModel, field, reason)
}
