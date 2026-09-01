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
)

const (
	consultingIdempotencyHeader   = "Idempotency-Key"
	maximumConsultingRequestBytes = 16 << 10
)

var ErrInvalidConsultingAPI = errors.New("invalid Gateway Consulting API")

type ConsultingUseCases interface {
	Submit(context.Context, consulting.SubmitLeadInput) (consulting.SubmitLeadResult, error)
}

type ConsultingAPI struct {
	logger *slog.Logger
	leads  ConsultingUseCases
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
		"id": result.Lead.ID, "status": result.Lead.Status,
		"submittedAt": result.Lead.SubmittedAt, "replayed": result.Replayed,
	})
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
