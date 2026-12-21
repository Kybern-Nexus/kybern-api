package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

type LearningHistoryUseCases interface {
	Mine(context.Context, academy.UserID, academy.EnrollmentID, int, int) (academy.HistoricalLearning, error)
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
