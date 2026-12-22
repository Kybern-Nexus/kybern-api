package httpapi

import (
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

type LearningHistoryUseCases interface {
	Mine(context.Context, academy.UserID, academy.EnrollmentID, int, int) (academy.HistoricalLearning, error)
}

type AssignmentHistoryUseCases interface {
	Assignments(context.Context, academy.UserID, academy.EnrollmentID, int, int) (academy.HistoricalAssignmentPage, error)
}
type HistoricalFileUseCases interface {
	OpenHistoricalFile(context.Context, academy.UserID, string, string) (io.ReadCloser, academy.HistoricalAssignmentFile, error)
}

func (api *AcademyAPI) ConfigureHistoricalFiles(service HistoricalFileUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.historicalFiles = service
	return nil
}
func (api *AcademyAPI) openHistoricalFile(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	body, file, err := api.historicalFiles.OpenHistoricalFile(r.Context(), actor, r.PathValue("resultID"), r.PathValue("fileID"))
	if err != nil {
		api.writeError(w, r, "historical_file", err)
		return
	}
	defer body.Close()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Filename}))
	w.Header().Set("Content-Length", strconv.FormatInt(file.SizeBytes, 10))
	_, _ = io.CopyN(w, body, file.SizeBytes)
}

func (api *AcademyAPI) ConfigureAssignmentHistory(service AssignmentHistoryUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.assignmentHistory = service
	return nil
}
func (api *AcademyAPI) getAssignmentHistory(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset := 20, 0
	for key, dst := range map[string]*int{"limit": &limit, "offset": &offset} {
		if raw := r.URL.Query().Get(key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				api.writeError(w, r, "assignment_history", academy.ErrInvalidModel)
				return
			}
			*dst = n
		}
	}
	value, err := api.assignmentHistory.Assignments(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "assignment_history", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	WriteSuccess(w, http.StatusOK, value)
}

func (api *AcademyAPI) ConfigureLearningHistory(service LearningHistoryUseCases) error {
	if api == nil || service == nil {
		return ErrInvalidAcademyAPI
	}
	api.learningHistory = service
	return nil
}
func (api *AcademyAPI) getLearningHistory(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset := 20, 0
	for key, dst := range map[string]*int{"limit": &limit, "offset": &offset} {
		if raw := r.URL.Query().Get(key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				api.writeError(w, r, "learning_history", academy.ErrInvalidModel)
				return
			}
			*dst = n
		}
	}
	value, err := api.learningHistory.Mine(r.Context(), actor, academy.EnrollmentID(r.PathValue("enrollmentID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "learning_history", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	WriteSuccess(w, http.StatusOK, value)
}
