package academy

import (
	"net/url"
	"time"
)

const (
	MaximumCurriculumWeeks        = 104
	MaximumCurriculumMaterials    = 100
	maximumCurriculumWeekTitle    = 200
	maximumCurriculumWeekSummary  = 2000
	maximumCurriculumMaterialName = 200
	maximumCurriculumMaterialURL  = 2048
	maximumMaterialDescription    = 1000
)

type CurriculumMaterialKind string

const (
	CurriculumMaterialKindLink       CurriculumMaterialKind = "link"
	CurriculumMaterialKindDocument   CurriculumMaterialKind = "document"
	CurriculumMaterialKindVideo      CurriculumMaterialKind = "video"
	CurriculumMaterialKindRepository CurriculumMaterialKind = "repository"
)

func (kind CurriculumMaterialKind) valid() bool {
	switch kind {
	case CurriculumMaterialKindLink,
		CurriculumMaterialKindDocument,
		CurriculumMaterialKindVideo,
		CurriculumMaterialKindRepository:
		return true
	default:
		return false
	}
}

type CurriculumMaterial struct {
	ID          CurriculumMaterialID
	WeekID      CurriculumWeekID
	Position    int
	Kind        CurriculumMaterialKind
	Title       string
	URL         string
	Description string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type CurriculumWeek struct {
	ID                  CurriculumWeekID
	CurriculumVersionID CurriculumVersionID
	Position            int
	Title               string
	Summary             string
	Materials           []CurriculumMaterial
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type CurriculumContent struct {
	CurriculumVersionID CurriculumVersionID
	Weeks               []CurriculumWeek
	UpdatedAt           time.Time
}

type CurriculumMaterialDraft struct {
	Kind        CurriculumMaterialKind
	Title       string
	URL         string
	Description string
}

type CurriculumWeekDraft struct {
	Title     string
	Summary   string
	Materials []CurriculumMaterialDraft
}

func NewCurriculumMaterial(
	id CurriculumMaterialID,
	weekID CurriculumWeekID,
	position int,
	draft CurriculumMaterialDraft,
	at time.Time,
) (CurriculumMaterial, error) {
	material := CurriculumMaterial{
		ID: id, WeekID: weekID, Position: position, Kind: draft.Kind,
		Title: draft.Title, URL: draft.URL, Description: draft.Description,
		CreatedAt: at, UpdatedAt: at,
	}
	if err := material.Validate(); err != nil {
		return CurriculumMaterial{}, err
	}
	return material, nil
}

func (material CurriculumMaterial) Validate() error {
	if err := validateCurriculumMaterialID(material.ID); err != nil {
		return err
	}
	if err := validateCurriculumWeekID(material.WeekID); err != nil {
		return err
	}
	if material.Position < 1 || material.Position > MaximumCurriculumMaterials {
		return invalidField("curriculum_material_position", "must be between 1 and 100")
	}
	if !material.Kind.valid() {
		return invalidField("curriculum_material_kind", "is unsupported")
	}
	if err := validateText("curriculum_material_title", material.Title, true, maximumCurriculumMaterialName); err != nil {
		return err
	}
	if err := validateMaterialURL(material.URL); err != nil {
		return err
	}
	if err := validateText("curriculum_material_description", material.Description, false, maximumMaterialDescription); err != nil {
		return err
	}
	return validateTimeline(material.CreatedAt, material.UpdatedAt)
}

func NewCurriculumWeek(
	id CurriculumWeekID,
	versionID CurriculumVersionID,
	position int,
	title string,
	summary string,
	materials []CurriculumMaterial,
	at time.Time,
) (CurriculumWeek, error) {
	week := CurriculumWeek{
		ID: id, CurriculumVersionID: versionID, Position: position,
		Title: title, Summary: summary,
		Materials: append([]CurriculumMaterial(nil), materials...),
		CreatedAt: at, UpdatedAt: at,
	}
	if week.Materials == nil {
		week.Materials = []CurriculumMaterial{}
	}
	if err := week.Validate(); err != nil {
		return CurriculumWeek{}, err
	}
	return week, nil
}

func (week CurriculumWeek) Validate() error {
	if err := validateCurriculumWeekID(week.ID); err != nil {
		return err
	}
	if err := validateCurriculumVersionID(week.CurriculumVersionID); err != nil {
		return err
	}
	if week.Position < 1 || week.Position > MaximumCurriculumWeeks {
		return invalidField("curriculum_week_position", "must be between 1 and 104")
	}
	if err := validateText("curriculum_week_title", week.Title, true, maximumCurriculumWeekTitle); err != nil {
		return err
	}
	if err := validateText("curriculum_week_summary", week.Summary, false, maximumCurriculumWeekSummary); err != nil {
		return err
	}
	if len(week.Materials) > MaximumCurriculumMaterials {
		return invalidField("curriculum_materials", "must not contain more than 100 items")
	}
	for index, material := range week.Materials {
		if err := material.Validate(); err != nil {
			return err
		}
		if material.WeekID != week.ID {
			return invalidField("curriculum_material_week_id", "must match its week")
		}
		if material.Position != index+1 {
			return invalidField("curriculum_material_position", "must be contiguous and ordered")
		}
	}
	return validateTimeline(week.CreatedAt, week.UpdatedAt)
}

func NewCurriculumContent(
	versionID CurriculumVersionID,
	weeks []CurriculumWeek,
	updatedAt time.Time,
) (CurriculumContent, error) {
	content := CurriculumContent{
		CurriculumVersionID: versionID,
		Weeks:               append([]CurriculumWeek(nil), weeks...),
		UpdatedAt:           updatedAt,
	}
	if content.Weeks == nil {
		content.Weeks = []CurriculumWeek{}
	}
	if err := content.Validate(); err != nil {
		return CurriculumContent{}, err
	}
	return content, nil
}

func (content CurriculumContent) Validate() error {
	if err := validateCurriculumVersionID(content.CurriculumVersionID); err != nil {
		return err
	}
	if content.UpdatedAt.IsZero() {
		return invalidField("updated_at", "is required")
	}
	if len(content.Weeks) > MaximumCurriculumWeeks {
		return invalidField("curriculum_weeks", "must not contain more than 104 items")
	}
	for index, week := range content.Weeks {
		if err := week.Validate(); err != nil {
			return err
		}
		if week.CurriculumVersionID != content.CurriculumVersionID {
			return invalidField("curriculum_week_version_id", "must match its curriculum version")
		}
		if week.Position != index+1 {
			return invalidField("curriculum_week_position", "must be contiguous and ordered")
		}
	}
	return nil
}

func (content CurriculumContent) ReadyForReview() bool {
	return content.Validate() == nil && len(content.Weeks) > 0
}

func validateMaterialURL(value string) error {
	if err := validateText("curriculum_material_url", value, true, maximumCurriculumMaterialURL); err != nil {
		return err
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" ||
		parsed.User != nil || parsed.Fragment != "" {
		return invalidField("curriculum_material_url", "must be an absolute HTTPS URL without credentials or a fragment")
	}
	return nil
}
