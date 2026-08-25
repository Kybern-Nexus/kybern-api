package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	projectPublishedEventType = "content.project.published.v1"
	contentEventSource        = "kybern-api/content"
)

const projectProjection = `
    id::text,slug,title,summary,description,tags,repository_url,case_study_url,
    live_url,cover_image_url,display_order,featured,status,
    created_by_user_id::text,updated_by_user_id::text,version,
    published_at,unpublished_at,created_at,updated_at`

type Database interface {
	database.DBTX
	WithinTransaction(context.Context, func(database.Transaction) error) error
}

type PostgreSQLStore struct{ db Database }

func NewPostgreSQLStore(db Database) *PostgreSQLStore { return &PostgreSQLStore{db: db} }

func NewPostgreSQLService(db Database, authorizer Authorizer) (*Service, error) {
	if db == nil {
		return nil, ErrUnavailable
	}
	return NewService(NewPostgreSQLStore(db), authorizer, randomIDGenerator{}, utcClock{})
}

type profileExperienceJSON struct {
	ID, ProfileID, Role, Company, StartedOn, WorkType, LocationType, Location, Description string
	Position                                                                               int
	EndedOn                                                                                *string
	IsCurrent                                                                              bool
}

type profileEducationJSON struct {
	ID, ProfileID, Degree, Institution, StartedOn, ProgramType string
	Position                                                   int
	EndedOn                                                    *string
}

type profileCertificationJSON struct {
	ID, ProfileID, Name string
	Position            int
	IssuedYear          int
}

type profileSkillJSON struct {
	ID, ProfileID, Name string
	Position            int
}

func (store *PostgreSQLStore) Profile(ctx context.Context) (Profile, error) {
	if store == nil || store.db == nil {
		return Profile{}, ErrUnavailable
	}
	var value Profile
	var experiences, education, certifications, skills []byte
	err := store.db.QueryRow(ctx, `
        SELECT p.id::text,p.bio,p.avatar_url,p.public_email,p.phone,p.whatsapp_number,
               p.location,p.github_url,p.linkedin_url,p.twitter_url,
               p.created_by_user_id::text,p.updated_by_user_id::text,p.version,p.created_at,p.updated_at,
               COALESCE((SELECT jsonb_agg(jsonb_build_object(
                   'ID',e.id::text,'ProfileID',e.profile_id::text,'Position',e.position,
                   'Role',e.role,'Company',e.company,'StartedOn',to_char(e.started_on,'YYYY-MM-DD'),
                   'EndedOn',CASE WHEN e.ended_on IS NULL THEN NULL ELSE to_char(e.ended_on,'YYYY-MM-DD') END,
                   'IsCurrent',e.is_current,'WorkType',e.work_type,'LocationType',e.location_type,
                   'Location',e.location,'Description',e.description) ORDER BY e.position)
                   FROM content.profile_experiences e WHERE e.profile_id=p.id),'[]'::jsonb),
               COALESCE((SELECT jsonb_agg(jsonb_build_object(
                   'ID',e.id::text,'ProfileID',e.profile_id::text,'Position',e.position,
                   'Degree',e.degree,'Institution',e.institution,'StartedOn',to_char(e.started_on,'YYYY-MM-DD'),
                   'EndedOn',CASE WHEN e.ended_on IS NULL THEN NULL ELSE to_char(e.ended_on,'YYYY-MM-DD') END,
                   'ProgramType',e.program_type) ORDER BY e.position)
                   FROM content.profile_education e WHERE e.profile_id=p.id),'[]'::jsonb),
               COALESCE((SELECT jsonb_agg(jsonb_build_object(
                   'ID',c.id::text,'ProfileID',c.profile_id::text,'Position',c.position,
                   'Name',c.name,'IssuedYear',c.issued_year) ORDER BY c.position)
                   FROM content.profile_certifications c WHERE c.profile_id=p.id),'[]'::jsonb),
               COALESCE((SELECT jsonb_agg(jsonb_build_object(
                   'ID',s.id::text,'ProfileID',s.profile_id::text,'Position',s.position,'Name',s.name) ORDER BY s.position)
                   FROM content.profile_skills s WHERE s.profile_id=p.id),'[]'::jsonb)
        FROM content.public_profiles p WHERE p.singleton_key`,
	).Scan(&value.ID, &value.Bio, &value.AvatarURL, &value.PublicEmail, &value.Phone, &value.WhatsAppNumber,
		&value.Location, &value.GitHubURL, &value.LinkedInURL, &value.TwitterURL,
		&value.CreatedBy, &value.UpdatedBy, &value.Version, &value.CreatedAt, &value.UpdatedAt,
		&experiences, &education, &certifications, &skills)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrProfileNotFound
	}
	if err != nil {
		return Profile{}, mapReadError("read public profile", err)
	}
	if err := decodeProfileSections(&value, experiences, education, certifications, skills); err != nil {
		return Profile{}, err
	}
	return value, nil
}

func (store *PostgreSQLStore) ReplaceProfile(ctx context.Context, value Profile, expectedVersion int64) (Profile, error) {
	if store == nil || store.db == nil {
		return Profile{}, ErrUnavailable
	}
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if expectedVersion == 0 {
			_, err := tx.Exec(ctx, `INSERT INTO content.public_profiles (
                id,bio,avatar_url,public_email,phone,whatsapp_number,location,
                github_url,linkedin_url,twitter_url,created_by_user_id,updated_by_user_id,
                version,created_at,updated_at
            ) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::uuid,$12::uuid,$13,$14,$15)`,
				value.ID, value.Bio, value.AvatarURL, value.PublicEmail, value.Phone, value.WhatsAppNumber, value.Location,
				value.GitHubURL, value.LinkedInURL, value.TwitterURL, value.CreatedBy, value.UpdatedBy, value.Version, value.CreatedAt, value.UpdatedAt)
			if err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE content.public_profiles SET
            bio=$1,avatar_url=$2,public_email=$3,phone=$4,whatsapp_number=$5,location=$6,
            github_url=$7,linkedin_url=$8,twitter_url=$9,updated_by_user_id=$10::uuid,
            version=$11,updated_at=$12 WHERE id=$13::uuid AND version=$14`,
				value.Bio, value.AvatarURL, value.PublicEmail, value.Phone, value.WhatsAppNumber, value.Location,
				value.GitHubURL, value.LinkedInURL, value.TwitterURL, value.UpdatedBy, value.Version, value.UpdatedAt, value.ID, expectedVersion)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return ErrConcurrentUpdate
			}
		}
		for _, table := range []string{"profile_experiences", "profile_education", "profile_certifications", "profile_skills"} {
			if _, err := tx.Exec(ctx, `DELETE FROM content.`+table+` WHERE profile_id=$1::uuid`, value.ID); err != nil {
				return err
			}
		}
		return insertProfileSections(ctx, tx, value)
	})
	if err != nil {
		return Profile{}, mapWriteError("replace public profile", err)
	}
	return value, nil
}

func insertProfileSections(ctx context.Context, tx database.Transaction, value Profile) error {
	for _, item := range value.Experiences {
		if _, err := tx.Exec(ctx, `INSERT INTO content.profile_experiences (id,profile_id,position,role,company,started_on,ended_on,is_current,work_type,location_type,location,description) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, item.ID, value.ID, item.Position, item.Role, item.Company, item.StartedOn, item.EndedOn, item.IsCurrent, item.WorkType, item.LocationType, item.Location, item.Description); err != nil {
			return err
		}
	}
	for _, item := range value.Education {
		if _, err := tx.Exec(ctx, `INSERT INTO content.profile_education (id,profile_id,position,degree,institution,started_on,ended_on,program_type) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8)`, item.ID, value.ID, item.Position, item.Degree, item.Institution, item.StartedOn, item.EndedOn, item.ProgramType); err != nil {
			return err
		}
	}
	for _, item := range value.Certifications {
		if _, err := tx.Exec(ctx, `INSERT INTO content.profile_certifications (id,profile_id,position,name,issued_year) VALUES ($1::uuid,$2::uuid,$3,$4,$5)`, item.ID, value.ID, item.Position, item.Name, item.IssuedYear); err != nil {
			return err
		}
	}
	for _, item := range value.Skills {
		if _, err := tx.Exec(ctx, `INSERT INTO content.profile_skills (id,profile_id,position,name) VALUES ($1::uuid,$2::uuid,$3,$4)`, item.ID, value.ID, item.Position, item.Name); err != nil {
			return err
		}
	}
	return nil
}

func (store *PostgreSQLStore) ListPublicProjects(ctx context.Context, limit, offset int) (ProjectPage, error) {
	return store.listProjects(ctx, ProjectStatusPublished, true, limit, offset)
}

func (store *PostgreSQLStore) PublicProject(ctx context.Context, slug string) (Project, error) {
	return store.projectRow(ctx, `SELECT `+projectProjection+` FROM content.projects WHERE slug=$1 AND status='published'`, slug)
}

func (store *PostgreSQLStore) ListProjects(ctx context.Context, status *ProjectStatus, limit, offset int) (ProjectPage, error) {
	if status == nil {
		return store.listProjects(ctx, "", false, limit, offset)
	}
	return store.listProjects(ctx, *status, false, limit, offset)
}

func (store *PostgreSQLStore) Project(ctx context.Context, id ProjectID) (Project, error) {
	return store.projectRow(ctx, `SELECT `+projectProjection+` FROM content.projects WHERE id=$1::uuid`, id)
}

func (store *PostgreSQLStore) CreateProject(ctx context.Context, value Project) (Project, error) {
	stored, err := scanProject(store.db.QueryRow(ctx, `INSERT INTO content.projects (
        id,slug,title,summary,description,tags,repository_url,case_study_url,live_url,cover_image_url,
        display_order,featured,status,created_by_user_id,updated_by_user_id,version,
        published_at,unpublished_at,created_at,updated_at
    ) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14::uuid,$15::uuid,$16,$17,$18,$19,$20)
    RETURNING `+projectProjection,
		value.ID, value.Slug, value.Title, value.Summary, value.Description, value.Tags, value.RepositoryURL, value.CaseStudyURL, value.LiveURL, value.CoverImageURL,
		value.DisplayOrder, value.Featured, value.Status, value.CreatedBy, value.UpdatedBy, value.Version, value.PublishedAt, value.UnpublishedAt, value.CreatedAt, value.UpdatedAt))
	return stored, mapOptionalWriteError("create Content project", err)
}

func (store *PostgreSQLStore) UpdateProject(ctx context.Context, value Project, expectedVersion int64) (Project, error) {
	stored, err := scanProject(store.db.QueryRow(ctx, `UPDATE content.projects SET
        slug=$1,title=$2,summary=$3,description=$4,tags=$5,repository_url=$6,case_study_url=$7,
        live_url=$8,cover_image_url=$9,display_order=$10,featured=$11,updated_by_user_id=$12::uuid,
        version=$13,updated_at=$14 WHERE id=$15::uuid AND version=$16 AND status<>'published'
        RETURNING `+projectProjection,
		value.Slug, value.Title, value.Summary, value.Description, value.Tags, value.RepositoryURL, value.CaseStudyURL,
		value.LiveURL, value.CoverImageURL, value.DisplayOrder, value.Featured, value.UpdatedBy, value.Version, value.UpdatedAt, value.ID, expectedVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrConcurrentUpdate
	}
	return stored, mapOptionalWriteError("update Content project", err)
}

func (store *PostgreSQLStore) PublishProject(ctx context.Context, value Project, expectedVersion int64) (Project, error) {
	var stored Project
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var err error
		stored, err = scanProject(tx.QueryRow(ctx, `UPDATE content.projects SET status='published',updated_by_user_id=$1::uuid,version=$2,published_at=$3,unpublished_at=NULL,updated_at=$3 WHERE id=$4::uuid AND version=$5 AND status<>'published' RETURNING `+projectProjection, value.UpdatedBy, value.Version, value.UpdatedAt, value.ID, expectedVersion))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConcurrentUpdate
		}
		if err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]any{
			"operation":   "project_published",
			"projectId":   stored.ID,
			"slug":        stored.Slug,
			"version":     stored.Version,
			"publishedAt": stored.PublishedAt,
		})
		if err != nil {
			return err
		}
		_, err = outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{Type: projectPublishedEventType, Version: 1, Source: contentEventSource, Subject: string(value.ID), Payload: payload, OccurredAt: value.UpdatedAt})
		return err
	})
	if err != nil {
		return Project{}, mapWriteError("publish Content project", err)
	}
	return stored, nil
}

func (store *PostgreSQLStore) UnpublishProject(ctx context.Context, value Project, expectedVersion int64) (Project, error) {
	stored, err := scanProject(store.db.QueryRow(ctx, `UPDATE content.projects SET status='unpublished',updated_by_user_id=$1::uuid,version=$2,unpublished_at=$3,updated_at=$3 WHERE id=$4::uuid AND version=$5 AND status='published' RETURNING `+projectProjection, value.UpdatedBy, value.Version, value.UpdatedAt, value.ID, expectedVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrConcurrentUpdate
	}
	return stored, mapOptionalWriteError("unpublish Content project", err)
}

func (store *PostgreSQLStore) listProjects(ctx context.Context, status ProjectStatus, public bool, limit, offset int) (ProjectPage, error) {
	filter := "($1::text='' OR status=$1)"
	order := "updated_at DESC,id"
	if public {
		filter = "status=$1"
		order = "featured DESC,display_order,published_at DESC,id"
	}
	query := `WITH filtered AS (SELECT ` + projectProjection + ` FROM content.projects WHERE ` + filter + `), page AS (SELECT * FROM filtered ORDER BY ` + order + ` LIMIT $2 OFFSET $3) SELECT COUNT(*),COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY ` + order + `) FROM page),'[]'::jsonb) FROM filtered`
	var encoded []byte
	value := ProjectPage{Limit: limit, Offset: offset}
	if err := store.db.QueryRow(ctx, query, status, limit, offset).Scan(&value.Total, &encoded); err != nil {
		return ProjectPage{}, mapReadError("list Content projects", err)
	}
	if err := json.Unmarshal(encoded, &value.Items); err != nil {
		return ProjectPage{}, fmt.Errorf("decode Content projects: %w", err)
	}
	return value, nil
}

func (store *PostgreSQLStore) projectRow(ctx context.Context, query string, argument any) (Project, error) {
	value, err := scanProject(store.db.QueryRow(ctx, query, argument))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrProjectNotFound
	}
	if err != nil {
		return Project{}, mapReadError("read Content project", err)
	}
	return value, nil
}

func scanProject(row pgx.Row) (Project, error) {
	var value Project
	err := row.Scan(&value.ID, &value.Slug, &value.Title, &value.Summary, &value.Description, &value.Tags,
		&value.RepositoryURL, &value.CaseStudyURL, &value.LiveURL, &value.CoverImageURL, &value.DisplayOrder,
		&value.Featured, &value.Status, &value.CreatedBy, &value.UpdatedBy, &value.Version,
		&value.PublishedAt, &value.UnpublishedAt, &value.CreatedAt, &value.UpdatedAt)
	return value, err
}

func decodeProfileSections(value *Profile, encodedExperiences, encodedEducation, encodedCertifications, encodedSkills []byte) error {
	var experiences []profileExperienceJSON
	var education []profileEducationJSON
	var certifications []profileCertificationJSON
	var skills []profileSkillJSON
	if err := json.Unmarshal(encodedExperiences, &experiences); err != nil {
		return fmt.Errorf("decode profile experiences: %w", err)
	}
	if err := json.Unmarshal(encodedEducation, &education); err != nil {
		return fmt.Errorf("decode profile education: %w", err)
	}
	if err := json.Unmarshal(encodedCertifications, &certifications); err != nil {
		return fmt.Errorf("decode profile certifications: %w", err)
	}
	if err := json.Unmarshal(encodedSkills, &skills); err != nil {
		return fmt.Errorf("decode profile skills: %w", err)
	}
	value.Experiences = make([]Experience, len(experiences))
	for index, item := range experiences {
		started, err := time.Parse("2006-01-02", item.StartedOn)
		if err != nil {
			return err
		}
		ended, err := parseOptionalDate(item.EndedOn)
		if err != nil {
			return err
		}
		value.Experiences[index] = Experience{ID: ExperienceID(item.ID), ProfileID: ProfileID(item.ProfileID), Position: item.Position, Role: item.Role, Company: item.Company, StartedOn: started, EndedOn: ended, IsCurrent: item.IsCurrent, WorkType: item.WorkType, LocationType: item.LocationType, Location: item.Location, Description: item.Description}
	}
	value.Education = make([]Education, len(education))
	for index, item := range education {
		started, err := time.Parse("2006-01-02", item.StartedOn)
		if err != nil {
			return err
		}
		ended, err := parseOptionalDate(item.EndedOn)
		if err != nil {
			return err
		}
		value.Education[index] = Education{ID: EducationID(item.ID), ProfileID: ProfileID(item.ProfileID), Position: item.Position, Degree: item.Degree, Institution: item.Institution, StartedOn: started, EndedOn: ended, ProgramType: item.ProgramType}
	}
	value.Certifications = make([]Certification, len(certifications))
	for index, item := range certifications {
		value.Certifications[index] = Certification{ID: CertificationID(item.ID), ProfileID: ProfileID(item.ProfileID), Position: item.Position, Name: item.Name, IssuedYear: item.IssuedYear}
	}
	value.Skills = make([]Skill, len(skills))
	for index, item := range skills {
		value.Skills[index] = Skill{ID: SkillID(item.ID), ProfileID: ProfileID(item.ProfileID), Position: item.Position, Name: item.Name}
	}
	return nil
}

func parseOptionalDate(value *string) (*time.Time, error) {
	if value == nil {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", *value)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func mapReadError(operation string, err error) error { return fmt.Errorf("%s: %w", operation, err) }

func mapOptionalWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	return mapWriteError(operation, err)
}

func mapWriteError(operation string, err error) error {
	if errors.Is(err, ErrConcurrentUpdate) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.ConstraintName == "projects_slug_key" {
			return ErrProjectSlugExists
		}
		if pgErr.Code == "23505" && pgErr.ConstraintName == "public_profiles_singleton_key_key" {
			return ErrConcurrentUpdate
		}
		if pgErr.Code == "23514" || pgErr.Code == "23502" || pgErr.Code == "23503" {
			return fmt.Errorf("%w: database rejected Content state", ErrInvalidModel)
		}
	}
	return fmt.Errorf("%s: %w", operation, err)
}
