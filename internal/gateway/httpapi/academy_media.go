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

type AssignmentMediaUseCases interface {
	UploadFile(context.Context, academy.UserID, academy.AssignmentID, string, io.Reader) (academy.AssignmentFileDraft, error)
	OpenFile(context.Context, academy.UserID, academy.AssignmentSubmissionID, academy.AssignmentSubmissionFileID) (io.ReadCloser, academy.AssignmentSubmissionFile, error)
}

func (api *AcademyAPI) ConfigureAssignmentMedia(media AssignmentMediaUseCases) {
	api.assignmentMedia = media
}
func (api *AcademyAPI) uploadAssignmentFile(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(2 * time.Minute))
	_ = controller.SetWriteDeadline(time.Now().Add(3 * time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, academy.MaximumAssignmentFileBytes+64*1024)
	multipart, err := r.MultipartReader()
	if err != nil {
		writeValidation(w)
		return
	}
	part, err := multipart.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		writeValidation(w)
		return
	}
	defer part.Close()
	file, err := api.assignmentMedia.UploadFile(r.Context(), actor, academy.AssignmentID(r.PathValue("assignmentID")), part.FileName(), part)
	if err != nil {
		api.writeError(w, r, "upload_assignment_file", err)
		return
	}
	if _, err := multipart.NextPart(); err != io.EOF {
		writeValidation(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// This receipt is the sole write-only reference supplied to SubmitAssignment.
	WriteSuccess(w, http.StatusCreated, assignmentFileRequest{ObjectKey: file.ObjectKey, Filename: file.Filename, ContentType: file.ContentType, SizeBytes: file.SizeBytes, SHA256: file.SHA256})
}
func (api *AcademyAPI) openAssignmentFile(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	body, file, err := api.assignmentMedia.OpenFile(r.Context(), actor, academy.AssignmentSubmissionID(r.PathValue("submissionID")), academy.AssignmentSubmissionFileID(r.PathValue("fileID")))
	if err != nil {
		api.writeError(w, r, "read_assignment_file", err)
		return
	}
	defer body.Close()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Filename}))
	w.Header().Set("Content-Length", strconv.FormatInt(file.SizeBytes, 10))
	// Downloads are fully authenticated on every request; keys and provider URLs
	// never enter a response, audit event, or browser history.
	_, _ = io.CopyN(w, body, file.SizeBytes)
}
