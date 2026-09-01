package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
)

const (
	consultingIdempotencyHeader   = "Idempotency-Key"
	maximumConsultingRequestBytes = 16 << 10
)

var ErrInvalidConsultingAPI = errors.New("invalid Gateway Consulting API")

type ConsultingUseCases interface {
	Submit(context.Context, consulting.SubmitLeadInput) (consulting.SubmitLeadResult, error)
}

type ConsultingAdministrationUseCases interface {
	List(context.Context, consulting.UserID, consulting.LeadFilters) (consulting.LeadPage, error)
	Detail(context.Context, consulting.UserID, consulting.LeadID) (consulting.LeadDetail, error)
	Assign(context.Context, consulting.AssignLeadInput) (consulting.Lead, error)
	ChangeStatus(context.Context, consulting.ChangeLeadStatusInput) (consulting.Lead, error)
	AddNote(context.Context, consulting.AddLeadNoteInput) (consulting.LeadNote, error)
}

type ConsultingAPI struct {
	logger         *slog.Logger
	leads          ConsultingUseCases
	sessions       *SessionMiddleware
	administration ConsultingAdministrationUseCases
}

func (api *ConsultingAPI) ConfigureAdministration(sessions *SessionMiddleware, administration ConsultingAdministrationUseCases) error {
	if api == nil || sessions == nil || administration == nil {
		return ErrInvalidConsultingAPI
	}
	api.sessions, api.administration = sessions, administration
	return nil
}

func NewConsultingAPI(logger *slog.Logger, leads ConsultingUseCases) (*ConsultingAPI, error) {
	if logger == nil || leads == nil {
		return nil, ErrInvalidConsultingAPI
	}
	return &ConsultingAPI{logger: logger, leads: leads}, nil
}

func (api *ConsultingAPI) Register(mux *http.ServeMux) error {
	if api == nil || mux == nil {
		return ErrInvalidConsultingAPI
	}
	mux.Handle("POST /v1/consulting/leads", http.HandlerFunc(api.submitLead))
	mux.HandleFunc("/v1/consulting/leads", methodNotAllowed(http.MethodPost))
	if api.sessions != nil && api.administration != nil {
		mux.Handle("GET /v1/admin/consulting/leads", api.sessions.Require(http.HandlerFunc(api.listLeads)))
		mux.Handle("GET /v1/admin/consulting/leads/{leadID}", api.sessions.Require(http.HandlerFunc(api.leadDetail)))
		mux.Handle("PUT /v1/admin/consulting/leads/{leadID}/assignment", api.sessions.RequireMutation(http.HandlerFunc(api.assignLead)))
		mux.Handle("POST /v1/admin/consulting/leads/{leadID}/status", api.sessions.RequireMutation(http.HandlerFunc(api.changeLeadStatus)))
		mux.Handle("POST /v1/admin/consulting/leads/{leadID}/notes", api.sessions.RequireMutation(http.HandlerFunc(api.addLeadNote)))
		mux.HandleFunc("/v1/admin/consulting/leads", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/admin/consulting/leads/{leadID}", methodNotAllowed(http.MethodGet))
		mux.HandleFunc("/v1/admin/consulting/leads/{leadID}/assignment", methodNotAllowed(http.MethodPut))
		mux.HandleFunc("/v1/admin/consulting/leads/{leadID}/status", methodNotAllowed(http.MethodPost))
		mux.HandleFunc("/v1/admin/consulting/leads/{leadID}/notes", methodNotAllowed(http.MethodPost))
	}
	return nil
}

type submitConsultingLeadRequest struct {
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Email     string `json:"email"`
	Company   string `json:"company"`
	Role      string `json:"role"`
	Message   string `json:"message"`
}

func (api *ConsultingAPI) submitLead(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	submission, err := consulting.ParseSubmissionKey(r.Header.Get(consultingIdempotencyHeader))
	if err != nil {
		writeConsultingValidation(w)
		return
	}
	var request submitConsultingLeadRequest
	if !decodeConsultingJSON(w, r, &request) {
		return
	}
	result, err := api.leads.Submit(r.Context(), consulting.SubmitLeadInput{
		FirstName: request.FirstName, LastName: request.LastName, Email: request.Email,
		Company: request.Company, Role: request.Role, Message: request.Message, Submission: submission,
	})
	if err != nil {
		api.writeError(w, r, err)
		return
	}
	status := http.StatusCreated
	if result.Replayed {
		status = http.StatusOK
	}
	api.logger.Info("Consulting lead captured", append(requestLogAttributes(r), "lead_id", result.Lead.ID, "replayed", result.Replayed)...)
	WriteSuccess(w, status, map[string]any{
		"id": result.Lead.ID, "status": consulting.LeadStatusNew,
		"submittedAt": result.Lead.SubmittedAt, "replayed": result.Replayed,
	})
}

func (api *ConsultingAPI) listLeads(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := consultingPrincipal(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	filters := consulting.LeadFilters{Limit: limit, Offset: offset}
	if raw := r.URL.Query().Get("status"); raw != "" {
		status := consulting.LeadStatus(raw)
		filters.Status = &status
	}
	if raw := r.URL.Query().Get("assignedToUserId"); raw != "" {
		assigned := consulting.UserID(raw)
		filters.AssignedTo = &assigned
	}
	page, err := api.administration.List(r.Context(), actor, filters)
	if err != nil {
		api.writeAdministrationError(w, r, "list_leads", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, lead := range page.Items {
		items = append(items, consultingLeadResponse(lead))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *ConsultingAPI) leadDetail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := consultingPrincipal(w, r)
	if !ok {
		return
	}
	detail, err := api.administration.Detail(r.Context(), actor, consulting.LeadID(r.PathValue("leadID")))
	if err != nil {
		api.writeAdministrationError(w, r, "read_lead", err)
		return
	}
	WriteSuccess(w, http.StatusOK, consultingLeadDetailResponse(detail))
}

type consultingAssignmentRequest struct {
	AssignedToUserID *consulting.UserID `json:"assignedToUserId"`
	Reason           string             `json:"reason"`
	ExpectedVersion  int64              `json:"expectedVersion"`
}

func (api *ConsultingAPI) assignLead(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := consultingPrincipal(w, r)
	if !ok {
		return
	}
	var request consultingAssignmentRequest
	if !decodeConsultingJSON(w, r, &request) {
		return
	}
	lead, err := api.administration.Assign(r.Context(), consulting.AssignLeadInput{
		ActorID: actor, LeadID: consulting.LeadID(r.PathValue("leadID")), AssignedTo: request.AssignedToUserID,
		Reason: request.Reason, ExpectedVersion: request.ExpectedVersion,
	})
	if err != nil {
		api.writeAdministrationError(w, r, "assign_lead", err)
		return
	}
	api.logAdministrationMutation(r, "assign_lead", actor, lead.ID)
	WriteSuccess(w, http.StatusOK, consultingLeadResponse(lead))
}

type consultingStatusRequest struct {
	Status          consulting.LeadStatus `json:"status"`
	Reason          string                `json:"reason"`
	ExpectedVersion int64                 `json:"expectedVersion"`
}

func (api *ConsultingAPI) changeLeadStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := consultingPrincipal(w, r)
	if !ok {
		return
	}
	var request consultingStatusRequest
	if !decodeConsultingJSON(w, r, &request) {
		return
	}
	lead, err := api.administration.ChangeStatus(r.Context(), consulting.ChangeLeadStatusInput{
		ActorID: actor, LeadID: consulting.LeadID(r.PathValue("leadID")), Status: request.Status,
		Reason: request.Reason, ExpectedVersion: request.ExpectedVersion,
	})
	if err != nil {
		api.writeAdministrationError(w, r, "change_lead_status", err)
		return
	}
	api.logAdministrationMutation(r, "change_lead_status", actor, lead.ID)
	WriteSuccess(w, http.StatusOK, consultingLeadResponse(lead))
}

type consultingNoteRequest struct {
	Body string `json:"body"`
}

func (api *ConsultingAPI) addLeadNote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := consultingPrincipal(w, r)
	if !ok {
		return
	}
	var request consultingNoteRequest
	if !decodeConsultingJSON(w, r, &request) {
		return
	}
	note, err := api.administration.AddNote(r.Context(), consulting.AddLeadNoteInput{
		ActorID: actor, LeadID: consulting.LeadID(r.PathValue("leadID")), Body: request.Body,
	})
	if err != nil {
		api.writeAdministrationError(w, r, "add_lead_note", err)
		return
	}
	api.logAdministrationMutation(r, "add_lead_note", actor, note.LeadID)
	WriteSuccess(w, http.StatusCreated, consultingLeadNoteResponse(note))
}

func decodeConsultingJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		WriteError(w, http.StatusUnsupportedMediaType, APIError{Code: "UNSUPPORTED_MEDIA_TYPE", Message: "Content-Type must be application/json."})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maximumConsultingRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		writeConsultingValidation(w)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeConsultingValidation(w)
		return false
	}
	return true
}

func writeConsultingValidation(w http.ResponseWriter) {
	WriteError(w, http.StatusBadRequest, APIError{Code: "VALIDATION_FAILED", Message: "The request is invalid."})
}

func (api *ConsultingAPI) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, consulting.ErrInvalidLead), errors.Is(err, consulting.ErrInvalidSubmissionKey):
		writeConsultingValidation(w)
	case errors.Is(err, consulting.ErrIdempotencyConflict):
		WriteError(w, http.StatusConflict, APIError{Code: "IDEMPOTENCY_CONFLICT", Message: "The idempotency key was already used for a different request."})
	default:
		api.logger.Error("Consulting lead capture failed", append(requestLogAttributes(r), "error", err)...)
		WriteError(w, http.StatusServiceUnavailable, APIError{Code: "CONSULTING_UNAVAILABLE", Message: "Consulting is temporarily unavailable."})
	}
}

func consultingPrincipal(w http.ResponseWriter, r *http.Request) (consulting.UserID, bool) {
	principal, ok := gatewayauth.PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, http.StatusServiceUnavailable, authenticationUnavailableError())
		return "", false
	}
	return consulting.UserID(principal.UserID), true
}

func (api *ConsultingAPI) writeAdministrationError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, consulting.ErrInvalidLead):
		writeConsultingValidation(w)
	case errors.Is(err, consulting.ErrForbidden):
		WriteError(w, http.StatusForbidden, APIError{Code: "CONSULTING_FORBIDDEN", Message: "You are not permitted to perform this operation."})
	case errors.Is(err, consulting.ErrLeadNotFound):
		WriteError(w, http.StatusNotFound, APIError{Code: "CONSULTING_NOT_FOUND", Message: "The requested Consulting lead was not found."})
	case errors.Is(err, consulting.ErrConflict), errors.Is(err, consulting.ErrConcurrentUpdate), errors.Is(err, consulting.ErrInvalidTransition):
		WriteError(w, http.StatusConflict, APIError{Code: "CONSULTING_CONFLICT", Message: "Consulting lead state changed or conflicts with this request."})
	default:
		api.logger.Error("Consulting administration operation failed", append(requestLogAttributes(r), "operation", operation, "error", err)...)
		WriteError(w, http.StatusServiceUnavailable, APIError{Code: "CONSULTING_UNAVAILABLE", Message: "Consulting is temporarily unavailable."})
	}
}

func (api *ConsultingAPI) logAdministrationMutation(r *http.Request, operation string, actor consulting.UserID, leadID consulting.LeadID) {
	api.logger.Info("Consulting administration mutation", append(requestLogAttributes(r), "operation", operation, "actor_id", actor, "lead_id", leadID)...)
}

func consultingLeadResponse(value consulting.Lead) map[string]any {
	return map[string]any{
		"id": value.ID, "firstName": value.FirstName, "lastName": value.LastName,
		"email": value.Email, "company": value.Company, "role": value.Role, "message": value.Message,
		"status": value.Status, "assignedToUserId": value.AssignedTo, "assignedAt": value.AssignedAt,
		"closedAt": value.ClosedAt, "version": value.Version, "submittedAt": value.SubmittedAt, "updatedAt": value.UpdatedAt,
	}
}

func consultingLeadDetailResponse(value consulting.LeadDetail) map[string]any {
	statuses := make([]any, 0, len(value.Statuses))
	for _, item := range value.Statuses {
		statuses = append(statuses, map[string]any{"id": item.ID, "from": item.From, "to": item.To, "actorUserId": item.ActorID, "reason": item.Reason, "createdAt": item.CreatedAt})
	}
	assignments := make([]any, 0, len(value.Assignments))
	for _, item := range value.Assignments {
		assignments = append(assignments, map[string]any{"id": item.ID, "fromUserId": item.From, "toUserId": item.To, "actorUserId": item.ActorID, "reason": item.Reason, "createdAt": item.CreatedAt})
	}
	notes := make([]any, 0, len(value.Notes))
	for _, item := range value.Notes {
		notes = append(notes, consultingLeadNoteResponse(item))
	}
	return map[string]any{"lead": consultingLeadResponse(value.Lead), "statusHistory": statuses, "assignmentHistory": assignments, "notes": notes}
}

func consultingLeadNoteResponse(value consulting.LeadNote) map[string]any {
	return map[string]any{"id": value.ID, "leadId": value.LeadID, "authorUserId": value.AuthorID, "body": value.Body, "createdAt": value.CreatedAt}
}
