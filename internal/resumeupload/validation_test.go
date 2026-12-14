package resumeupload

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/resumes"
)

func TestMetadataValidation(t *testing.T) {
	tests := []struct {
		name     string
		document notifications.Document
		wantType resumes.MediaType
		wantName string
		wantErr  error
	}{
		{
			name: "PDF accepted",
			document: notifications.Document{
				FileID: "pdf", OriginalName: "cv.pdf", DeclaredMIME: string(resumes.MediaTypePDF),
			},
			wantType: resumes.MediaTypePDF,
			wantName: "cv.pdf",
		},
		{
			name:     "DOCX accepted without MIME",
			document: notifications.Document{FileID: "docx", OriginalName: "резюме.docx"},
			wantType: resumes.MediaTypeDOCX,
			wantName: "резюме.docx",
		},
		{
			name: "unsupported MIME accepted after content validation",
			document: notifications.Document{
				FileID: "pdf", OriginalName: "cv.pdf", DeclaredMIME: "application/octet-stream",
			},
			wantType: resumes.MediaTypePDF,
			wantName: "cv.pdf",
		},
		{
			name:     "path traversal basename",
			document: notifications.Document{FileID: "pdf", OriginalName: "../../private/cv.pdf"},
			wantType: resumes.MediaTypePDF,
			wantName: "cv.pdf",
		},
		{
			name:     "Windows path traversal basename",
			document: notifications.Document{FileID: "pdf", OriginalName: `..\..\cv.pdf`},
			wantType: resumes.MediaTypePDF,
			wantName: "cv.pdf",
		},
		{
			name:     "unsupported extension",
			document: notifications.Document{FileID: "doc", OriginalName: "cv.doc"},
			wantErr:  ErrUnsupportedFormat,
		},
		{
			name: "MIME extension conflict",
			document: notifications.Document{
				FileID: "conflict", OriginalName: "cv.pdf", DeclaredMIME: string(resumes.MediaTypeDOCX),
			},
			wantErr: ErrConflictingFormat,
		},
		{
			name: "oversized declared",
			document: notifications.Document{
				FileID: "large", OriginalName: "cv.pdf", DeclaredSize: 101,
			},
			wantErr: ErrFileTooLarge,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validateMetadata(&tt.document, 100)
			if !errorsIs(err, tt.wantErr) {
				t.Fatalf("validateMetadata() error = %v, want %v", err, tt.wantErr)
			}
			if err == nil && (got.MediaType != tt.wantType || got.OriginalName != tt.wantName) {
				t.Fatalf("metadata = %+v", got)
			}
		})
	}
}

func TestContentValidation(t *testing.T) {
	pdf := writeTestFile(t, []byte("%PDF-1.7\nbody"))
	if err := validateContent(pdf, fileSize(t, pdf), resumes.MediaTypePDF); err != nil {
		t.Fatalf("valid PDF: %v", err)
	}

	invalidPDF := writeTestFile(t, []byte("not a PDF"))
	if err := validateContent(invalidPDF, fileSize(t, invalidPDF), resumes.MediaTypePDF); err != ErrInvalidContent {
		t.Fatalf("invalid PDF error = %v", err)
	}

	empty := writeTestFile(t, nil)
	if err := validateContent(empty, 0, resumes.MediaTypePDF); err != ErrEmptyFile {
		t.Fatalf("empty error = %v", err)
	}

	docx := writeDOCX(t, true)
	if err := validateContent(docx, fileSize(t, docx), resumes.MediaTypeDOCX); err != nil {
		t.Fatalf("valid DOCX: %v", err)
	}

	incompleteDOCX := writeDOCX(t, false)
	if err := validateContent(
		incompleteDOCX,
		fileSize(t, incompleteDOCX),
		resumes.MediaTypeDOCX,
	); err != ErrInvalidContent {
		t.Fatalf("incomplete DOCX error = %v", err)
	}

	notZIP := writeTestFile(t, []byte("PK but not zip"))
	if err := validateContent(notZIP, fileSize(t, notZIP), resumes.MediaTypeDOCX); err != ErrInvalidContent {
		t.Fatalf("invalid DOCX error = %v", err)
	}
}

func TestObjectKeyNeverUsesFilenameOrTelegramIdentity(t *testing.T) {
	key := objectKey("user-uuid", "resume-uuid", ".pdf")
	if key != "resumes/user-uuid/resume-uuid/original.pdf" {
		t.Fatalf("key = %q", key)
	}
	if filepath.Base(key) != "original.pdf" {
		t.Fatalf("unsafe object key = %q", key)
	}
}

func writeTestFile(t *testing.T, content []byte) *os.File {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "resume-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if _, err := file.Write(content); err != nil {
		t.Fatal(err)
	}
	return file
}

func writeDOCX(t *testing.T, complete bool) *os.File {
	t.Helper()
	file := writeTestFile(t, nil)
	writer := zip.NewWriter(file)
	for _, name := range []string{"[Content_Types].xml", "word/document.xml"} {
		if !complete && name == "word/document.xml" {
			continue
		}
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte("<xml/>")); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return file
}

func fileSize(t *testing.T, file *os.File) int64 {
	t.Helper()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func errorsIs(got, want error) bool {
	if want == nil {
		return got == nil
	}
	return got == want
}
