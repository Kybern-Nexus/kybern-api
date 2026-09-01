package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/content"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/publiccache"
)

const maximumContentRequestBytes = 256 * 1024

var ErrInvalidContentAPI = errors.New("invalid Gateway Content API")

type ContentUseCases interface {
	PublicProfile(context.Context) (content.Profile, error)
	AdministrationProfile(context.Context, content.UserID) (content.Profile, error)
	ReplaceProfile(context.Context, content.ReplaceProfileInput) (content.Profile, error)
	ListPublicProjects(context.Context, int, int) (content.ProjectPage, error)
	PublicProject(context.Context, string) (content.Project, error)
	ListProjects(context.Context, content.UserID, *content.ProjectStatus, int, int) (content.ProjectPage, error)
	CreateProject(context.Context, content.CreateProjectInput) (content.Project, error)
	UpdateProject(context.Context, content.UpdateProjectInput) (content.Project, error)
	PublishProject(context.Context, content.ProjectMutationInput) (content.Project, error)
	UnpublishProject(context.Context, content.ProjectMutationInput) (content.Project, error)
}

type ContentAPI struct {
	logger      *slog.Logger
	sessions    *SessionMiddleware
	content     ContentUseCases
	publicCache *publiccache.Cache
}

func NewContentAPI(logger *slog.Logger, sessions *SessionMiddleware, useCases ContentUseCases) (*ContentAPI, error) {
	if logger == nil || sessions == nil || useCases == nil {
		return nil, ErrInvalidContentAPI
	}
	return &ContentAPI{logger: logger, sessions: sessions, content: useCases}, nil
}

func (api *ContentAPI) ConfigurePublicCache(cache *publiccache.Cache) error {
	if api == nil || cache == nil {
		return ErrInvalidContentAPI
	}
	api.publicCache = cache
	return nil
}

func (api *ContentAPI) Register(mux *http.ServeMux) error {
	if api == nil || mux == nil {
		return ErrInvalidContentAPI
	}
	api.publicRoute(mux, "GET /v1/content/profile", publiccache.GroupProfile, func(*http.Request) string {
		return "profile:v1"
	}, http.HandlerFunc(api.publicProfile))
	api.publicRoute(mux, "GET /v1/content/projects", publiccache.GroupProjects, func(r *http.Request) string {
		return publiccache.CanonicalPageKey("projects:v1", r)
	}, http.HandlerFunc(api.publicProjects))
	api.publicRoute(mux, "GET /v1/content/projects/{slug}", publiccache.GroupProjects, func(r *http.Request) string {
		return "project:v1:" + r.PathValue("slug")
	}, http.HandlerFunc(api.publicProject))
	api.route(mux, "GET /v1/admin/content/profile", api.sessions.Require(http.HandlerFunc(api.administrationProfile)))
	api.route(mux, "PUT /v1/admin/content/profile", api.sessions.RequireMutation(http.HandlerFunc(api.replaceProfile)))
	api.route(mux, "GET /v1/admin/content/projects", api.sessions.Require(http.HandlerFunc(api.administrationProjects)))
	api.route(mux, "POST /v1/admin/content/projects", api.sessions.RequireMutation(http.HandlerFunc(api.createProject)))
	api.route(mux, "PUT /v1/admin/content/projects/{projectID}", api.sessions.RequireMutation(http.HandlerFunc(api.updateProject)))
	api.route(mux, "POST /v1/admin/content/projects/{projectID}/publish", api.sessions.RequireMutation(http.HandlerFunc(api.publishProject)))
	api.route(mux, "POST /v1/admin/content/projects/{projectID}/unpublish", api.sessions.RequireMutation(http.HandlerFunc(api.unpublishProject)))
	mux.HandleFunc("/v1/content/profile", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/v1/content/projects", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/v1/content/projects/{slug}", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/v1/admin/content/profile", methodNotAllowed(http.MethodGet, http.MethodPut))
	mux.HandleFunc("/v1/admin/content/projects", methodNotAllowed(http.MethodGet, http.MethodPost))
	mux.HandleFunc("/v1/admin/content/projects/{projectID}", methodNotAllowed(http.MethodPut))
	mux.HandleFunc("/v1/admin/content/projects/{projectID}/publish", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/content/projects/{projectID}/unpublish", methodNotAllowed(http.MethodPost))
	return nil
}

func (api *ContentAPI) route(mux *http.ServeMux, pattern string, handler http.Handler) {
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// CNT-003 will introduce explicit public cache validators and invalidation.
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	}))
}

func (api *ContentAPI) publicRoute(mux *http.ServeMux, pattern, group string, key func(*http.Request) string, handler http.Handler) {
	if api.publicCache == nil {
		api.route(mux, pattern, handler)
		return
	}
	api.route(mux, pattern, api.publicCache.Handler(group, key, handler))
}

func (api *ContentAPI) publicProfile(w http.ResponseWriter, r *http.Request) {
	value, err := api.content.PublicProfile(r.Context())
	if err != nil {
		api.writeError(w, r, "read_public_profile", err)
		return
	}
	WriteSuccess(w, http.StatusOK, contentProfileResponse(value, false))
}

func (api *ContentAPI) administrationProfile(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	value, err := api.content.AdministrationProfile(r.Context(), actor)
	if err != nil {
		api.writeError(w, r, "read_administration_profile", err)
		return
	}
	WriteSuccess(w, http.StatusOK, contentProfileResponse(value, true))
}

func (api *ContentAPI) replaceProfile(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	var request replaceProfileRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	draft, err := request.draft()
	if err != nil {
		writeContentValidation(w)
		return
	}
	value, err := api.content.ReplaceProfile(r.Context(), content.ReplaceProfileInput{ActorID: actor, ExpectedVersion: request.ExpectedVersion, Draft: draft})
	if err != nil {
		api.writeError(w, r, "replace_profile", err)
		return
	}
	api.invalidatePublicCache(r, publiccache.GroupProfile, "replace_profile")
	api.logMutation(r, "replace_profile", actor, "profile_id", value.ID)
	WriteSuccess(w, http.StatusOK, contentProfileResponse(value, true))
}

func (api *ContentAPI) publicProjects(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.content.ListPublicProjects(r.Context(), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_public_projects", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, projectResponse(item, false))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *ContentAPI) publicProject(w http.ResponseWriter, r *http.Request) {
	value, err := api.content.PublicProject(r.Context(), r.PathValue("slug"))
	if err != nil {
		api.writeError(w, r, "read_public_project", err)
		return
	}
	WriteSuccess(w, http.StatusOK, projectResponse(value, false))
}

func (api *ContentAPI) administrationProjects(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	var status *content.ProjectStatus
	if raw := r.URL.Query().Get("status"); raw != "" {
		value := content.ProjectStatus(raw)
		status = &value
	}
	page, err := api.content.ListProjects(r.Context(), actor, status, limit, offset)
	if err != nil {
		api.writeError(w, r, "list_administration_projects", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, projectResponse(item, true))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *ContentAPI) createProject(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	var request projectRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	value, err := api.content.CreateProject(r.Context(), content.CreateProjectInput{ActorID: actor, Draft: request.draft()})
	if err != nil {
		api.writeError(w, r, "create_project", err)
		return
	}
	api.invalidatePublicCache(r, publiccache.GroupProjects, "create_project")
	api.logMutation(r, "create_project", actor, "project_id", value.ID)
	WriteSuccess(w, http.StatusCreated, projectResponse(value, true))
}

func (api *ContentAPI) updateProject(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	var request updateProjectRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	value, err := api.content.UpdateProject(r.Context(), content.UpdateProjectInput{ActorID: actor, ProjectID: content.ProjectID(r.PathValue("projectID")), ExpectedVersion: request.ExpectedVersion, Draft: request.Project.draft()})
	if err != nil {
		api.writeError(w, r, "update_project", err)
		return
	}
	api.invalidatePublicCache(r, publiccache.GroupProjects, "update_project")
	api.logMutation(r, "update_project", actor, "project_id", value.ID)
	WriteSuccess(w, http.StatusOK, projectResponse(value, true))
}

func (api *ContentAPI) publishProject(w http.ResponseWriter, r *http.Request) {
	api.projectLifecycle(w, r, true)
}
func (api *ContentAPI) unpublishProject(w http.ResponseWriter, r *http.Request) {
	api.projectLifecycle(w, r, false)
}

func (api *ContentAPI) projectLifecycle(w http.ResponseWriter, r *http.Request, publish bool) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	var request projectLifecycleRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	input := content.ProjectMutationInput{ActorID: actor, ProjectID: content.ProjectID(r.PathValue("projectID")), ExpectedVersion: request.ExpectedVersion}
	var value content.Project
	var err error
	operation := "unpublish_project"
	if publish {
		operation = "publish_project"
		value, err = api.content.PublishProject(r.Context(), input)
	} else {
		value, err = api.content.UnpublishProject(r.Context(), input)
	}
	if err != nil {
		api.writeError(w, r, operation, err)
		return
	}
	api.invalidatePublicCache(r, publiccache.GroupProjects, operation)
	api.logMutation(r, operation, actor, "project_id", value.ID)
	WriteSuccess(w, http.StatusOK, projectResponse(value, true))
}

func (api *ContentAPI) invalidatePublicCache(r *http.Request, group, operation string) {
	if api.publicCache == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Second)
	defer cancel()
	if err := api.publicCache.Invalidate(ctx, group); err != nil {
		api.logger.WarnContext(r.Context(), "Public cache invalidation failed", "cache_group", group, "operation", operation, "error", err)
	}
}

type replaceProfileRequest struct {
	ExpectedVersion int64                         `json:"expectedVersion"`
	Bio             string                        `json:"bio"`
	AvatarURL       string                        `json:"avatarUrl"`
	PublicEmail     string                        `json:"publicEmail"`
	Phone           string                        `json:"phone"`
	WhatsAppNumber  string                        `json:"whatsappNumber"`
	Location        string                        `json:"location"`
	GitHubURL       string                        `json:"githubUrl"`
	LinkedInURL     string                        `json:"linkedInUrl"`
	TwitterURL      string                        `json:"twitterUrl"`
	Experiences     []profileExperienceRequest    `json:"experiences"`
	Education       []profileEducationRequest     `json:"education"`
	Certifications  []profileCertificationRequest `json:"certifications"`
	Skills          []string                      `json:"skills"`
}

type profileExperienceRequest struct {
	Role         string  `json:"role"`
	Company      string  `json:"company"`
	StartedOn    string  `json:"startedOn"`
	EndedOn      *string `json:"endedOn"`
	IsCurrent    bool    `json:"isCurrent"`
	WorkType     string  `json:"workType"`
	LocationType string  `json:"locationType"`
	Location     string  `json:"location"`
	Description  string  `json:"description"`
}
type profileEducationRequest struct {
	Degree      string  `json:"degree"`
	Institution string  `json:"institution"`
	StartedOn   string  `json:"startedOn"`
	EndedOn     *string `json:"endedOn"`
	ProgramType string  `json:"programType"`
}
type profileCertificationRequest struct {
	Name       string `json:"name"`
	IssuedYear int    `json:"issuedYear"`
}

func (request replaceProfileRequest) draft() (content.ProfileDraft, error) {
	value := content.ProfileDraft{Bio: request.Bio, AvatarURL: request.AvatarURL, PublicEmail: request.PublicEmail, Phone: request.Phone, WhatsAppNumber: request.WhatsAppNumber, Location: request.Location, GitHubURL: request.GitHubURL, LinkedInURL: request.LinkedInURL, TwitterURL: request.TwitterURL, Certifications: make([]content.CertificationDraft, len(request.Certifications)), Skills: append([]string(nil), request.Skills...)}
	value.Experiences = make([]content.ExperienceDraft, len(request.Experiences))
	for index, item := range request.Experiences {
		started, err := parseContentDate(item.StartedOn)
		if err != nil {
			return content.ProfileDraft{}, err
		}
		ended, err := parseOptionalContentDate(item.EndedOn)
		if err != nil {
			return content.ProfileDraft{}, err
		}
		value.Experiences[index] = content.ExperienceDraft{Role: item.Role, Company: item.Company, StartedOn: started, EndedOn: ended, IsCurrent: item.IsCurrent, WorkType: item.WorkType, LocationType: item.LocationType, Location: item.Location, Description: item.Description}
	}
	value.Education = make([]content.EducationDraft, len(request.Education))
	for index, item := range request.Education {
		started, err := parseContentDate(item.StartedOn)
		if err != nil {
			return content.ProfileDraft{}, err
		}
		ended, err := parseOptionalContentDate(item.EndedOn)
		if err != nil {
			return content.ProfileDraft{}, err
		}
		value.Education[index] = content.EducationDraft{Degree: item.Degree, Institution: item.Institution, StartedOn: started, EndedOn: ended, ProgramType: item.ProgramType}
	}
	for index, item := range request.Certifications {
		value.Certifications[index] = content.CertificationDraft{Name: item.Name, IssuedYear: item.IssuedYear}
	}
	return value, nil
}

type projectRequest struct {
	Slug          string   `json:"slug"`
	Title         string   `json:"title"`
	Summary       string   `json:"summary"`
	Description   string   `json:"description"`
	Tags          []string `json:"tags"`
	RepositoryURL string   `json:"repositoryUrl"`
	CaseStudyURL  string   `json:"caseStudyUrl"`
	LiveURL       string   `json:"liveUrl"`
	CoverImageURL string   `json:"coverImageUrl"`
	DisplayOrder  int      `json:"displayOrder"`
	Featured      bool     `json:"featured"`
}

func (request projectRequest) draft() content.ProjectDraft {
	return content.ProjectDraft{Slug: request.Slug, Title: request.Title, Summary: request.Summary, Description: request.Description, Tags: request.Tags, RepositoryURL: request.RepositoryURL, CaseStudyURL: request.CaseStudyURL, LiveURL: request.LiveURL, CoverImageURL: request.CoverImageURL, DisplayOrder: request.DisplayOrder, Featured: request.Featured}
}

type updateProjectRequest struct {
	ExpectedVersion int64          `json:"expectedVersion"`
	Project         projectRequest `json:"project"`
}
type projectLifecycleRequest struct {
	ExpectedVersion int64 `json:"expectedVersion"`
}

func parseContentDate(raw string) (time.Time, error) { return time.Parse("2006-01-02", raw) }
func parseOptionalContentDate(raw *string) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	value, err := parseContentDate(*raw)
	return &value, err
}

func contentPrincipal(w http.ResponseWriter, r *http.Request) (content.UserID, bool) {
	principal, ok := gatewayauth.PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, http.StatusServiceUnavailable, authenticationUnavailableError())
		return "", false
	}
	return content.UserID(principal.UserID), true
}

func decodeContentJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		WriteError(w, http.StatusUnsupportedMediaType, APIError{Code: "UNSUPPORTED_MEDIA_TYPE", Message: "Content-Type must be application/json."})
		return false
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, maximumContentRequestBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		writeContentValidation(w)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeContentValidation(w)
		return false
	}
	return true
}

func writeContentValidation(w http.ResponseWriter) {
	WriteError(w, http.StatusBadRequest, APIError{Code: "VALIDATION_FAILED", Message: "The request is invalid."})
}

func (api *ContentAPI) writeError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, content.ErrInvalidModel):
		writeContentValidation(w)
	case errors.Is(err, content.ErrProfileNotFound), errors.Is(err, content.ErrProjectNotFound):
		WriteError(w, http.StatusNotFound, APIError{Code: "CONTENT_NOT_FOUND", Message: "The requested Content resource was not found."})
	case errors.Is(err, content.ErrForbidden):
		WriteError(w, http.StatusForbidden, APIError{Code: "CONTENT_FORBIDDEN", Message: "You are not permitted to perform this operation."})
	case errors.Is(err, content.ErrProjectSlugExists), errors.Is(err, content.ErrConflict), errors.Is(err, content.ErrConcurrentUpdate):
		WriteError(w, http.StatusConflict, APIError{Code: "CONTENT_CONFLICT", Message: "Content state changed or conflicts with this request."})
	default:
		api.logger.Error("Content HTTP operation failed", append(requestLogAttributes(r), "operation", operation, "error", err)...)
		WriteError(w, http.StatusServiceUnavailable, APIError{Code: "CONTENT_UNAVAILABLE", Message: "Content is temporarily unavailable."})
	}
}

func (api *ContentAPI) logMutation(r *http.Request, operation string, actor content.UserID, key string, value any) {
	api.logger.Info("Content HTTP mutation", append(requestLogAttributes(r), "operation", operation, "actor_id", actor, key, value)...)
}

func contentProfileResponse(value content.Profile, administration bool) map[string]any {
	experiences := make([]any, 0, len(value.Experiences))
	for _, item := range value.Experiences {
		experiences = append(experiences, map[string]any{"role": item.Role, "company": item.Company, "startedOn": item.StartedOn.Format("2006-01-02"), "endedOn": formatContentDate(item.EndedOn), "isCurrent": item.IsCurrent, "workType": item.WorkType, "locationType": item.LocationType, "location": item.Location, "description": item.Description})
	}
	education := make([]any, 0, len(value.Education))
	for _, item := range value.Education {
		education = append(education, map[string]any{"degree": item.Degree, "institution": item.Institution, "startedOn": item.StartedOn.Format("2006-01-02"), "endedOn": formatContentDate(item.EndedOn), "programType": item.ProgramType})
	}
	certifications := make([]any, 0, len(value.Certifications))
	for _, item := range value.Certifications {
		certifications = append(certifications, map[string]any{"name": item.Name, "issuedYear": item.IssuedYear})
	}
	skills := make([]string, 0, len(value.Skills))
	for _, item := range value.Skills {
		skills = append(skills, item.Name)
	}
	result := map[string]any{"bio": value.Bio, "avatarUrl": value.AvatarURL, "publicEmail": value.PublicEmail, "phone": value.Phone, "whatsappNumber": value.WhatsAppNumber, "location": value.Location, "githubUrl": value.GitHubURL, "linkedInUrl": value.LinkedInURL, "twitterUrl": value.TwitterURL, "experiences": experiences, "education": education, "certifications": certifications, "skills": skills, "updatedAt": value.UpdatedAt}
	if administration {
		result["id"] = value.ID
		result["version"] = value.Version
		result["createdByUserId"] = value.CreatedBy
		result["updatedByUserId"] = value.UpdatedBy
		result["createdAt"] = value.CreatedAt
	}
	return result
}

func projectResponse(value content.Project, administration bool) map[string]any {
	result := map[string]any{"id": value.ID, "slug": value.Slug, "title": value.Title, "summary": value.Summary, "description": value.Description, "tags": value.Tags, "repositoryUrl": value.RepositoryURL, "caseStudyUrl": value.CaseStudyURL, "liveUrl": value.LiveURL, "coverImageUrl": value.CoverImageURL, "displayOrder": value.DisplayOrder, "featured": value.Featured, "publishedAt": value.PublishedAt, "updatedAt": value.UpdatedAt}
	if administration {
		result["status"] = value.Status
		result["version"] = value.Version
		result["unpublishedAt"] = value.UnpublishedAt
		result["createdByUserId"] = value.CreatedBy
		result["updatedByUserId"] = value.UpdatedBy
		result["createdAt"] = value.CreatedAt
	}
	return result
}

func formatContentDate(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.Format("2006-01-02")
}
