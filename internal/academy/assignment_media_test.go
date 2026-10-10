package academy

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestAssignmentUploadContentValidation(t *testing.T) {
	for _, test := range []struct{ name, filename, body, want string }{
		{"pdf", "evidence.pdf", "%PDF-1.7\n%%EOF", "application/pdf"},
		{"plain text", "notes.md", "# Deployment notes\nHealthy service", "text/plain"},
		{"html is escaped as text", "notes.txt", "<script>alert(1)</script>", "text/plain"},
		{"forged pdf", "evidence.pdf", "<html>not a PDF</html>", ""},
		{"active html", "evidence.html", "<html>private</html>", ""},
		{"svg", "evidence.svg", "<svg></svg>", ""},
		{"executable", "evidence.exe", "MZbinary", ""},
		{"binary text", "notes.txt", "abc\x00def", ""},
		{"invalid UTF8", "notes.txt", "\xff", ""},
		{"forged PNG", "evidence.png", "not an image", ""},
		{"forged docx", "evidence.docx", "not a ZIP", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := assignmentUploadType(test.filename, []byte(test.body))
			if test.want == "" {
				if err == nil {
					t.Fatal("unsafe content accepted")
				}
			} else if err != nil || got != test.want {
				t.Fatalf("type=%s err=%v", got, err)
			}
		})
	}
	var body bytes.Buffer
	archive := zip.NewWriter(&body)
	for _, name := range []string{"[Content_Types].xml", "word/document.xml"} {
		part, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte("<document/>"))
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := assignmentUploadType("evidence.docx", body.Bytes()); err != nil || got != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Fatal("DOCX content not recognized")
	}
	if got, err := assignmentUploadType("project.zip", body.Bytes()); err != nil || got != "application/zip" {
		t.Fatal("ZIP content not recognized")
	}
}
