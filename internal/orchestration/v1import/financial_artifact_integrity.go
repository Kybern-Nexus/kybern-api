package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"sort"
	"time"
)

const maxFinancialArtifactBytes int64 = 64 << 20
const maxFinancialArtifactBundleBytes int64 = 256 << 20

var ErrFinancialArtifacts = errors.New("financial evidence artifact verification failed")

type FinancialArtifactIntegrityReport struct {
	FinancialEvidenceReport
	ArtifactsExpected         int   `json:"artifacts_expected"`
	ArtifactsVerified         int   `json:"artifacts_verified"`
	ArtifactBytesVerified     int64 `json:"artifact_bytes_verified"`
	ArtifactIntegrityVerified bool  `json:"artifact_integrity_verified"`
}

// VerifyFinancialArtifacts checks original bytes, not their external origin or
// record semantics. Current source and reviewer authority are checked both
// before accessing the private bundle and before publishing success.
func VerifyFinancialArtifacts(ctx context.Context, v VerifiedFinancialEvidenceReview, sourceURL, targetURL, directory string) (FinancialArtifactIntegrityReport, error) {
	r := FinancialArtifactIntegrityReport{FinancialEvidenceReport: FinancialEvidenceReport{Status: "blocked"}}
	if !v.verified || v.config.Version != 4 || v.evidence.Version != 4 || len(v.evidence.Rows) == 0 || v.config.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	base, err := ValidateFinancialEvidenceReview(ctx, v, sourceURL, targetURL)
	r.FinancialEvidenceReport = base
	r.Status = "blocked"
	if err != nil {
		return r, err
	}
	// The existing archive helper opens a private 0700 directory through a
	// confined os.Root. Files here are originals rather than encrypted archives.
	root, err := openArchiveDirectory(directory)
	if err != nil {
		return r, ErrFinancialArtifacts
	}
	defer root.Close()
	unique := map[string]bool{}
	for _, row := range v.evidence.Rows {
		unique[row.EvidenceSHA256], unique[row.FeeEvidenceSHA256] = true, true
	}
	digests := make([]string, 0, len(unique))
	for digest := range unique {
		digests = append(digests, digest)
	}
	sort.Strings(digests)
	r.ArtifactsExpected = len(digests)
	for _, digest := range digests {
		limit := min(maxFinancialArtifactBytes, maxFinancialArtifactBundleBytes-r.ArtifactBytesVerified)
		n, err := verifyFinancialArtifact(ctx, root, digest, limit)
		if err != nil {
			return r, safeError(ctx, err)
		}
		r.ArtifactBytesVerified += n
		r.ArtifactsVerified++
	}
	info, err := root.Stat(".")
	if err != nil || info.Mode().Perm() != 0700 {
		return r, ErrFinancialArtifacts
	}
	base, err = ValidateFinancialEvidenceReview(ctx, v, sourceURL, targetURL)
	r.FinancialEvidenceReport = base
	r.Status = "blocked"
	if err != nil {
		return r, err
	}
	r.Status = "financial_artifact_bytes_verified_read_only"
	r.ArtifactIntegrityVerified = true
	return r, nil
}

func verifyFinancialArtifact(ctx context.Context, root *os.Root, digest string, limit int64) (int64, error) {
	decoded, err := hex.DecodeString(digest)
	if err != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != digest || ctx.Err() != nil {
		return 0, ErrFinancialArtifacts
	}
	info, err := root.Lstat(digest)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() < 1 || info.Size() > limit {
		return 0, ErrFinancialArtifacts
	}
	f, err := root.Open(digest)
	if err != nil {
		return 0, ErrFinancialArtifacts
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Mode().Perm() != 0600 {
		return 0, ErrFinancialArtifacts
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(financialArtifactReader{ctx, f}, limit+1))
	if err != nil || n != info.Size() || hex.EncodeToString(hash.Sum(nil)) != digest {
		return 0, ErrFinancialArtifacts
	}
	after, err := f.Stat()
	if err != nil || after.Size() != n || after.Mode().Perm() != 0600 || !after.ModTime().Equal(info.ModTime()) {
		return 0, ErrFinancialArtifacts
	}
	pathInfo, err := root.Lstat(digest)
	if err != nil || !pathInfo.Mode().IsRegular() || pathInfo.Mode().Perm() != 0600 || !os.SameFile(info, pathInfo) {
		return 0, ErrFinancialArtifacts
	}
	return n, nil
}

type financialArtifactReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r financialArtifactReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
