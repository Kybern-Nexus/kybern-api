package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"slices"
	"time"
)

// AcademyArchiveProof is signed as part of a version-4/5 catalogue apply review.
// The encrypted file is evidence, not permission to import or extend retention.
type AcademyArchiveProof struct {
	RunID  string `json:"run_id"`
	SHA256 string `json:"sha256"`
}

func (p AcademyArchiveProof) validate() error {
	h, e := hex.DecodeString(p.SHA256)
	if !canonicalUUID(p.RunID) || e != nil || len(h) != 32 || hex.EncodeToString(h) != p.SHA256 {
		return ErrConfig
	}
	return nil
}

// verifyCatalogueArchive compares every archived value with the exact bounded
// source rows already checked by the importer, not just the envelope's counts.
// A key holder cannot substitute values merely by re-encrypting the envelope.
func verifyCatalogueArchive(c AcademyCurriculumReview, directory string, encryptionKey, reviewKey []byte, records []archiveRecord, now time.Time) error {
	if (c.Version != 4 && c.Version != 5) || c.Archive == nil || c.Archive.validate() != nil {
		return ErrArchive
	}
	root, e := openArchiveDirectory(directory)
	if e != nil {
		return ErrArchive
	}
	defer root.Close()
	raw, e := readArchiveFile(root, c.Archive.RunID+".karchive")
	if e != nil {
		return ErrArchive
	}
	h := sha256.Sum256(raw)
	if hex.EncodeToString(h[:]) != c.Archive.SHA256 {
		return ErrArchive
	}
	plain, e := unsealArchive(encryptionKey, raw)
	if e != nil {
		return ErrArchive
	}
	defer clear(plain)
	var p archivePayload
	d := json.NewDecoder(bytes.NewReader(plain))
	d.DisallowUnknownFields()
	if !uniqueFields(plain) || d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF {
		return ErrArchive
	}
	var untrusted AcademyArchiveReview
	if json.Unmarshal(p.Review, &untrusted) != nil {
		return ErrArchive
	}
	// Export authority is evaluated at creation; current retention and the
	// catalogue's fresh signature are checked independently. Source pins must
	// still match the current ETL, unlike offline disposal of old archives.
	v, e := VerifyAcademyArchiveReview(p.Review, p.Signature, ed25519.PublicKey(reviewKey), untrusted.CreatedAt)
	if e != nil {
		return ErrArchive
	}
	a, b := v.config, c.Catalogue.Config
	if c.Version == 4 && a.Version != 1 || c.Version == 5 && (a.Version != 2 || c.DeferredHistoryPolicy != DeferredAcademyHistoryPolicy) || validateAcademyArchiveRecords(a, p.Records) != nil {
		return ErrArchive
	}
	if a.RunID != c.Archive.RunID || a.Namespace != b.Namespace || a.ActorID != b.ActorID || a.SourceCommit != b.SourceCommit || a.MigrationTree != b.MigrationTree || a.SourceDatabase != b.SourceDatabase || a.TargetDatabase != b.TargetDatabase || !a.CutoverAt.Equal(b.CutoverAt) || a.SourceRows != b.SourceRows || a.SourceSHA256 != b.SourceSHA256 || a.CurriculumRows != c.CurriculumRows || a.CurriculumSHA256 != c.CurriculumSHA256 || !archiveKeyMatches(a, encryptionKey) || now.Before(a.CreatedAt) || !now.Before(a.deleteAt()) || !slices.Equal(p.Records, records) {
		return ErrArchive
	}
	return nil
}
