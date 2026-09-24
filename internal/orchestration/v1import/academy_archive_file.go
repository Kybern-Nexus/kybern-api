package v1import

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/google/uuid"
)

const maxArchivePlaintext = 64 << 20
const archiveMagic = "KYBERN-ACADEMY-ARCHIVE-V1\x00"

// The operating-system account and separately held encryption key are the
// archive access boundary. No command emits decrypted source records.
func openArchiveDirectory(path string) (*os.Root, error) {
	info, e := os.Lstat(path)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, ErrArchive
	}
	r, e := os.OpenRoot(path)
	if e != nil {
		return nil, ErrArchive
	}
	actual, e := r.Stat(".")
	if e != nil || !os.SameFile(info, actual) || actual.Mode().Perm() != 0700 {
		r.Close()
		return nil, ErrArchive
	}
	return r, nil
}

func archiveCipher(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 || bytes.Equal(key, make([]byte, 32)) {
		return nil, ErrArchive
	}
	b, e := aes.NewCipher(key)
	if e != nil {
		return nil, ErrArchive
	}
	a, e := cipher.NewGCMWithRandomNonce(b)
	if e != nil {
		return nil, ErrArchive
	}
	return a, nil
}

func sealArchive(key, plain []byte) ([]byte, error) {
	if len(plain) > maxArchivePlaintext {
		return nil, ErrArchive
	}
	a, e := archiveCipher(key)
	if e != nil {
		return nil, e
	}
	return a.Seal([]byte(archiveMagic), nil, plain, []byte(archiveMagic)), nil
}

func unsealArchive(key, raw []byte) ([]byte, error) {
	if len(raw) > maxArchivePlaintext+128 || !bytes.HasPrefix(raw, []byte(archiveMagic)) {
		return nil, ErrArchive
	}
	a, e := archiveCipher(key)
	if e != nil {
		return nil, e
	}
	plain, e := a.Open(nil, nil, raw[len(archiveMagic):], []byte(archiveMagic))
	if e != nil {
		return nil, ErrArchive
	}
	return plain, nil
}

func readArchiveFile(root *os.Root, name string) ([]byte, error) {
	i, e := root.Lstat(name)
	if e != nil || !i.Mode().IsRegular() || i.Mode().Perm() != 0600 || i.Size() > maxArchivePlaintext+128 {
		return nil, ErrArchive
	}
	f, e := root.Open(name)
	if e != nil {
		return nil, ErrArchive
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(i, actual) || !actual.Mode().IsRegular() || actual.Mode().Perm() != 0600 {
		return nil, ErrArchive
	}
	b, e := io.ReadAll(io.LimitReader(f, maxArchivePlaintext+129))
	if e != nil || len(b) > maxArchivePlaintext+128 {
		return nil, ErrArchive
	}
	return b, nil
}

func writeAcademyArchive(directory, runID string, key, plain []byte) (bool, string, error) {
	if !canonicalUUID(runID) {
		return false, "", ErrArchive
	}
	root, e := openArchiveDirectory(directory)
	if e != nil {
		return false, "", e
	}
	defer root.Close()
	name := runID + ".karchive"
	replay := func() (bool, string, error) {
		raw, e := readArchiveFile(root, name)
		if e != nil {
			return false, "", ErrArchive
		}
		stored, e := unsealArchive(key, raw)
		if e != nil {
			return false, "", ErrArchive
		}
		defer clear(stored)
		if !bytes.Equal(stored, plain) {
			return false, "", ErrArchive
		}
		h := sha256.Sum256(raw)
		return false, hex.EncodeToString(h[:]), nil
	}
	if _, e := root.Lstat(name); e == nil {
		return replay()
	} else if !os.IsNotExist(e) {
		return false, "", ErrArchive
	}
	raw, e := sealArchive(key, plain)
	if e != nil {
		return false, "", e
	}
	// Publish by a no-replace hard link: concurrent writers cannot overwrite a
	// completed archive. The temporary file contains ciphertext only.
	tmp := ".archive-" + uuid.NewString() + ".pending"
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return false, "", ErrArchive
	}
	defer root.Remove(tmp)
	_, writeErr := f.Write(raw)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return false, "", ErrArchive
	}
	if e = root.Link(tmp, name); e != nil {
		if os.IsExist(e) {
			if root.Remove(tmp) != nil {
				return false, "", ErrArchive
			}
			return replay()
		}
		return false, "", ErrArchive
	}
	if root.Remove(tmp) != nil {
		return false, "", ErrArchive
	}
	d, e := root.Open(".")
	if e != nil {
		return false, "", ErrArchive
	}
	syncErr = d.Sync()
	d.Close()
	if syncErr != nil {
		return false, "", ErrArchive
	}
	h := sha256.Sum256(raw)
	return true, hex.EncodeToString(h[:]), nil
}

// MaintainAcademyArchive authenticates the envelope and its original signed
// policy. Review expiry limits export authority, not the archive's lifespan.
// Verification refuses expired archives; purge refuses unexpired ones.
func MaintainAcademyArchive(directory, runID string, encryptionKey, reviewKey []byte, purge bool) (AcademyArchiveReport, error) {
	return maintainAcademyArchive(directory, runID, encryptionKey, reviewKey, purge, time.Now())
}

func maintainAcademyArchive(directory, runID string, encryptionKey, reviewKey []byte, purge bool, now time.Time) (AcademyArchiveReport, error) {
	blocked := AcademyArchiveReport{Status: "blocked"}
	if !canonicalUUID(runID) {
		return blocked, ErrArchive
	}
	root, e := openArchiveDirectory(directory)
	if e != nil {
		return blocked, e
	}
	defer root.Close()
	name := runID + ".karchive"
	raw, e := readArchiveFile(root, name)
	if e != nil {
		return blocked, e
	}
	plain, e := unsealArchive(encryptionKey, raw)
	if e != nil {
		return blocked, e
	}
	defer clear(plain)
	var p archivePayload
	d := json.NewDecoder(bytes.NewReader(plain))
	d.DisallowUnknownFields()
	if !uniqueFields(plain) || d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF {
		return blocked, ErrArchive
	}
	// Obtain the asserted creation time only to validate historical authority;
	// do not trust any metadata until the independent review key verifies it.
	var untrusted AcademyArchiveReview
	if json.Unmarshal(p.Review, &untrusted) != nil {
		return blocked, ErrArchive
	}
	v, e := verifyAcademyArchiveReview(p.Review, p.Signature, ed25519.PublicKey(reviewKey), untrusted.CreatedAt, false)
	if e != nil || v.config.RunID != runID || !archiveKeyMatches(v.config, encryptionKey) || now.Before(v.config.CreatedAt) {
		return blocked, ErrArchive
	}
	c := v.config
	if len(p.Records) > 20000 {
		return blocked, ErrArchive
	}
	seen := map[string]bool{}
	for _, record := range p.Records {
		if !canonicalLegacyInteger(&record.SourceID) || seen[record.Entity+":"+record.SourceID] {
			return blocked, ErrArchive
		}
		seen[record.Entity+":"+record.SourceID] = true
		switch record.Entity {
		case "cohorts":
			if record.Field != "telegram_chat_id" || record.CohortID != "" || len(record.Value) > 4096 {
				return blocked, ErrArchive
			}
		case "cohort_weeks":
			if record.Field != "transcript" || !canonicalLegacyInteger(&record.CohortID) || len(record.Value) > 1048576 {
				return blocked, ErrArchive
			}
		default:
			return blocked, ErrArchive
		}
	}
	r := archiveReport(c, p.Records)
	if r.RoutingRows > c.SourceRows || r.TranscriptRows > c.CurriculumRows {
		return blocked, ErrArchive
	}
	h := sha256.Sum256(raw)
	r.SHA256 = hex.EncodeToString(h[:])
	expired := !now.Before(c.deleteAt())
	if purge {
		if !expired {
			return r, ErrArchive
		}
		// The owner-only directory is trusted against same-user path races.
		if root.Remove(name) != nil {
			return r, ErrArchive
		}
		d, e := root.Open(".")
		if e != nil {
			return r, ErrArchive
		}
		syncErr := d.Sync()
		d.Close()
		if syncErr != nil {
			return r, ErrArchive
		}
		r.Status = "archive_purged"
		return r, nil
	}
	if expired {
		return r, ErrArchive
	}
	r.Status = "archive_verified"
	r.ArchiveMaterialized = true
	return r, nil
}
