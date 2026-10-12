package academy

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/jackc/pgx/v5"
	"golang.org/x/image/font/sfnt"
)

//go:embed certificateassets/DejaVuSansCondensed.ttf
var certificateFont []byte

//go:embed certificateassets/academy-logo.png
var certificateLogo []byte

// Certificate is a read model of an approved graduation, not a new mutable
// award. Names come from the publication snapshot even after unpublication.
type Certificate struct {
	ID           string    `json:"id"`
	GraduateName string    `json:"graduateName"`
	CourseName   string    `json:"courseName"`
	AwardedAt    time.Time `json:"awardedAt"`
}

type CertificateStore interface {
	FindCertificate(context.Context, string, *UserID) (Certificate, error)
}

type CertificateService struct{ store CertificateStore }

func NewCertificateService(store CertificateStore) *CertificateService {
	return &CertificateService{store: store}
}

func (service *CertificateService) Mine(ctx context.Context, actor UserID, enrollment EnrollmentID) (Certificate, error) {
	if err := validateUserID("actor_id", actor); err != nil {
		return Certificate{}, err
	}
	if err := validateEnrollmentID(enrollment); err != nil {
		return Certificate{}, err
	}
	return service.store.FindCertificate(ctx, string(enrollment), &actor)
}

func (service *CertificateService) Verify(ctx context.Context, id string) (Certificate, error) {
	if !isCanonicalUUID(id) {
		return Certificate{}, ErrCapstoneNotFound
	}
	return service.store.FindCertificate(ctx, id, nil)
}

func (store *PostgreSQLCapstoneStore) FindCertificate(ctx context.Context, id string, actor *UserID) (Certificate, error) {
	var value Certificate
	query := `SELECT g.id::text,a.display_name,a.course_name,g.approved_at
 FROM academy.graduations g JOIN academy.alumni_profiles a ON a.graduation_id=g.id WHERE g.id=$1::uuid`
	args := []any{id}
	if actor != nil {
		query = `SELECT g.id::text,a.display_name,a.course_name,g.approved_at
 FROM academy.graduations g JOIN academy.alumni_profiles a ON a.graduation_id=g.id WHERE g.enrollment_id=$1::uuid AND g.user_id=$2::uuid`
		args = append(args, *actor)
	}
	err := store.db.QueryRow(ctx, query, args...).Scan(&value.ID, &value.GraduateName, &value.CourseName, &value.AwardedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Certificate{}, ErrCapstoneNotFound
	}
	// Never return database diagnostics containing personal snapshot data.
	if err != nil {
		return Certificate{}, ErrCapstoneUnavailable
	}
	return value, nil
}

// CertificatePDF embeds a UTF-8 font so names are not converted to ASCII.
// Its stable ID can be checked on the Academy verification page.
func CertificatePDF(value Certificate) ([]byte, error) {
	font, err := sfnt.Parse(certificateFont)
	if err != nil {
		return nil, ErrCapstoneUnavailable
	}
	var buffer sfnt.Buffer
	for _, runeValue := range value.GraduateName + value.CourseName {
		glyph, err := font.GlyphIndex(&buffer, runeValue)
		if err != nil || glyph == 0 {
			return nil, ErrCapstoneUnavailable
		}
	}
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetAutoPageBreak(false, 0)
	pdf.SetMargins(28, 20, 28)
	pdf.AddUTF8FontFromBytes("Kybern", "", certificateFont)
	pdf.AddPage()
	pdf.SetFillColor(249, 247, 241)
	pdf.Rect(0, 0, 297, 210, "F")
	pdf.SetDrawColor(176, 139, 57)
	pdf.Rect(12, 12, 273, 186, "D")
	pdf.Rect(15, 15, 267, 180, "D")
	pdf.SetTextColor(31, 35, 29)
	line := func(text string, y float64, size float64) {
		pdf.SetFont("Kybern", "", size)
		for pdf.GetStringWidth(text) > 239 && size > 6 {
			size--
			pdf.SetFont("Kybern", "", size)
		}
		pdf.SetXY(28, y)
		pdf.MultiCell(241, 9, text, "", "C", false)
	}
	pdf.RegisterImageOptionsReader("academy-logo", fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(certificateLogo))
	pdf.ImageOptions("academy-logo", 121.5, 21, 54, 19.2857, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
	line("Certificate of Completion", 47, 29)
	line("This certifies that", 72, 12)
	line(value.GraduateName, 87, 28)
	line("has successfully completed", 112, 12)
	line(value.CourseName, 126, 21)
	line("Awarded "+value.AwardedAt.UTC().Format("2 January 2006"), 151, 12)
	pdf.SetTextColor(94, 99, 89)
	line("Certificate ID: "+value.ID, 172, 9)
	line("Verify at academy.kybernnexus.com/verify/"+value.ID, 183, 9)
	pdf.SetTitle("Kybern Academy Certificate of Completion", true)
	pdf.SetAuthor("Kybern Academy", true)
	var output bytes.Buffer
	if err := pdf.Output(&output); err != nil {
		return nil, ErrCapstoneUnavailable
	}
	return output.Bytes(), nil
}
