package academy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
)

func (service *AssignmentService) ConfigureMedia(storage media.Storage) { service.media = storage }
func assignmentUploadPrefix(actor UserID, assignment AssignmentID) string {
	return "assignments/" + string(actor) + "/" + string(assignment) + "/"
}
func assignmentFileMetadata(file AssignmentFileDraft) media.Metadata {
	return media.Metadata{Filename: file.Filename, ContentType: file.ContentType, SizeBytes: file.SizeBytes, SHA256: file.SHA256}
}

// UploadFile authorizes the learner before reading or storing any bytes.
func (service *AssignmentService) UploadFile(ctx context.Context, actor UserID, id AssignmentID, filename string, reader io.Reader) (AssignmentFileDraft, error) {
	now, err := service.now()
	if err != nil {
		return AssignmentFileDraft{}, err
	}
	if err := validateUserID("actor_id", actor); err != nil {
		return AssignmentFileDraft{}, err
	}
	if err := validateAssignmentID(id); err != nil {
		return AssignmentFileDraft{}, err
	}
	assignment, err := service.store.FindAssignment(ctx, id)
	if err != nil {
		return AssignmentFileDraft{}, service.storeFailure("find upload assignment", err)
	}
	enrollment, err := service.store.FindAssignmentEnrollment(ctx, actor, assignment.CourseID)
	if err != nil || !enrollment.CanAccess() || enrollment.ActivatedAt == nil || enrollment.CourseID != assignment.CourseID {
		if err != nil && !errors.Is(err, ErrEnrollmentNotFound) {
			return AssignmentFileDraft{}, service.storeFailure("find upload enrollment", err)
		}
		return AssignmentFileDraft{}, ErrAssignmentForbidden
	}
	if !assignment.FilesAllowed || assignment.Status(now) != AssignmentStatusOpen {
		return AssignmentFileDraft{}, ErrAssignmentConflict
	}
	existing, err := service.store.FindLearnerAssignmentSubmission(ctx, id, enrollment.ID)
	if err == nil && (existing.Status == AssignmentSubmissionPassed || existing.RevisionCount >= MaximumAssignmentRevisions) {
		return AssignmentFileDraft{}, ErrAssignmentConflict
	}
	if err != nil && !errors.Is(err, ErrAssignmentSubmissionNotFound) {
		return AssignmentFileDraft{}, service.storeFailure("find upload submission", err)
	}
	if service.media == nil {
		return AssignmentFileDraft{}, ErrAssignmentUnavailable
	}
	if err := validateText("assignment_filename", filename, true, maximumAssignmentFilename); err != nil {
		return AssignmentFileDraft{}, err
	}
	if path.Base(filename) != filename || filename == "." || filename == ".." || strings.Contains(filename, "\\") {
		return AssignmentFileDraft{}, invalidField("assignment_filename", "must be a base filename")
	}
	body, err := io.ReadAll(io.LimitReader(reader, MaximumAssignmentFileBytes+1))
	if err != nil {
		return AssignmentFileDraft{}, invalidField("assignment_file", "could not be read")
	}
	if len(body) < 1 || int64(len(body)) > MaximumAssignmentFileBytes {
		return AssignmentFileDraft{}, invalidField("assignment_file_size", "must be between 1 byte and 50 MiB")
	}
	contentType, err := assignmentUploadType(filename, body)
	if err != nil {
		return AssignmentFileDraft{}, err
	}
	objectID, err := service.newID("assignment upload")
	if err != nil {
		return AssignmentFileDraft{}, err
	}
	hash := sha256.Sum256(body)
	file := AssignmentFileDraft{ObjectKey: assignmentUploadPrefix(actor, id) + objectID, Filename: filename, ContentType: contentType, SizeBytes: int64(len(body)), SHA256: hex.EncodeToString(hash[:])}
	if err := service.media.Put(ctx, file.ObjectKey, assignmentFileMetadata(file), bytes.NewReader(body)); err != nil {
		return AssignmentFileDraft{}, ErrAssignmentUnavailable
	}
	return file, nil
}

func assignmentUploadType(filename string, body []byte) (string, error) {
	detected := http.DetectContentType(body)
	switch strings.ToLower(path.Ext(filename)) {
	case ".pdf":
		if bytes.HasPrefix(body, []byte("%PDF-")) {
			return "application/pdf", nil
		}
	case ".png":
		if detected == "image/png" {
			return detected, nil
		}
	case ".jpg", ".jpeg":
		if detected == "image/jpeg" {
			return detected, nil
		}
	case ".webp":
		if detected == "image/webp" {
			return detected, nil
		}
	case ".txt", ".md", ".csv", ".log":
		if utf8.Valid(body) && !bytes.ContainsRune(body, 0) {
			return "text/plain", nil
		}
	case ".zip", ".docx":
		archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err == nil && len(archive.File) > 0 {
			if strings.ToLower(path.Ext(filename)) == ".zip" {
				return "application/zip", nil
			}
			contentTypes, document := false, false
			for _, f := range archive.File {
				contentTypes = contentTypes || f.Name == "[Content_Types].xml"
				document = document || f.Name == "word/document.xml"
			}
			if contentTypes && document {
				return "application/vnd.openxmlformats-officedocument.wordprocessingml.document", nil
			}
		}
	}
	return "", invalidField("assignment_file_type", "must be a PDF, PNG, JPEG, WebP, text document, DOCX or ZIP with matching content")
}

// OpenFile uses submission membership, never a caller-provided storage key.
// Existing course policy applies to managers; learners can read only their own
// revisions while their active/completed enrollment permits access.
func (service *AssignmentService) OpenFile(ctx context.Context, actor UserID, submissionID AssignmentSubmissionID, fileID AssignmentSubmissionFileID) (io.ReadCloser, AssignmentSubmissionFile, error) {
	now, err := service.now()
	if err != nil {
		return nil, AssignmentSubmissionFile{}, err
	}
	if err := validateUserID("actor_id", actor); err != nil {
		return nil, AssignmentSubmissionFile{}, err
	}
	if err := validateAssignmentSubmissionID(submissionID); err != nil {
		return nil, AssignmentSubmissionFile{}, err
	}
	if err := validateAssignmentSubmissionFileID(fileID); err != nil {
		return nil, AssignmentSubmissionFile{}, err
	}
	submission, assignment, err := service.store.FindAssignmentSubmission(ctx, submissionID)
	if err != nil {
		return nil, AssignmentSubmissionFile{}, service.storeFailure("find file submission", err)
	}
	if actor == submission.UserID {
		enrollment, err := service.store.FindAssignmentEnrollment(ctx, actor, assignment.CourseID)
		if err != nil && !errors.Is(err, ErrEnrollmentNotFound) {
			return nil, AssignmentSubmissionFile{}, service.storeFailure("find document enrollment", err)
		}
		if err != nil || enrollment.ID != submission.EnrollmentID || (enrollment.Status != EnrollmentStatusCompleted && !enrollment.CanAccess()) {
			return nil, AssignmentSubmissionFile{}, ErrAssignmentForbidden
		}
	} else if _, err := service.authorizeManagement(ctx, actor, assignment.CourseID, now); err != nil {
		return nil, AssignmentSubmissionFile{}, err
	}
	for _, revision := range submission.Revisions {
		for _, file := range revision.Files {
			if file.ID == fileID {
				if service.media == nil {
					return nil, AssignmentSubmissionFile{}, ErrAssignmentUnavailable
				}
				body, err := service.media.Open(ctx, file.ObjectKey, media.Metadata{Filename: file.Filename, ContentType: file.ContentType, SizeBytes: file.SizeBytes, SHA256: file.SHA256})
				if err != nil {
					return nil, AssignmentSubmissionFile{}, ErrAssignmentUnavailable
				}
				return body, file, nil
			}
		}
	}
	return nil, AssignmentSubmissionFile{}, ErrAssignmentSubmissionNotFound
}
