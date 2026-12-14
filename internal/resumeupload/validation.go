package resumeupload

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/resumes"
)

var (
	ErrUnsupportedFormat = errors.New("unsupported resume format")
	ErrConflictingFormat = errors.New("resume format metadata conflicts")
	ErrFileTooLarge      = errors.New("resume exceeds size limit")
	ErrEmptyFile         = errors.New("resume is empty")
	ErrInvalidContent    = errors.New("resume content is invalid")
)

const (
	maxDOCXEntries       = 1024
	maxDOCXExpandedBytes = 100 << 20
)

type validatedMetadata struct {
	OriginalName string
	MediaType    resumes.MediaType
	Extension    string
}

func validateMetadata(document *notifications.Document, maxBytes int64) (validatedMetadata, error) {
	if document == nil || strings.TrimSpace(document.FileID) == "" {
		return validatedMetadata{}, ErrUnsupportedFormat
	}
	if document.DeclaredSize > maxBytes {
		return validatedMetadata{}, ErrFileTooLarge
	}

	name := filepath.Base(strings.ReplaceAll(strings.TrimSpace(document.OriginalName), "\\", "/"))
	if name == "." || name == "/" || name == "" {
		return validatedMetadata{}, ErrUnsupportedFormat
	}
	extension := strings.ToLower(filepath.Ext(name))
	var mediaType resumes.MediaType
	switch extension {
	case ".pdf":
		mediaType = resumes.MediaTypePDF
	case ".docx":
		mediaType = resumes.MediaTypeDOCX
	default:
		return validatedMetadata{}, ErrUnsupportedFormat
	}

	declaredMIME := strings.TrimSpace(strings.ToLower(document.DeclaredMIME))
	if declaredMIME == string(resumes.MediaTypePDF) && mediaType != resumes.MediaTypePDF {
		return validatedMetadata{}, ErrConflictingFormat
	}
	if declaredMIME == string(resumes.MediaTypeDOCX) && mediaType != resumes.MediaTypeDOCX {
		return validatedMetadata{}, ErrConflictingFormat
	}
	return validatedMetadata{
		OriginalName: name,
		MediaType:    mediaType,
		Extension:    extension,
	}, nil
}

func validateContent(file *os.File, size int64, mediaType resumes.MediaType) error {
	if size == 0 {
		return ErrEmptyFile
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return ErrInvalidContent
	}
	switch mediaType {
	case resumes.MediaTypePDF:
		signature := make([]byte, 5)
		if _, err := io.ReadFull(file, signature); err != nil || string(signature) != "%PDF-" {
			return ErrInvalidContent
		}
		return nil
	case resumes.MediaTypeDOCX:
		return validateDOCX(file, size)
	default:
		return ErrUnsupportedFormat
	}
}

func validateDOCX(file *os.File, size int64) error {
	reader, err := zip.NewReader(file, size)
	if err != nil || len(reader.File) == 0 || len(reader.File) > maxDOCXEntries {
		return ErrInvalidContent
	}
	var (
		hasContentTypes bool
		hasDocument     bool
		expandedBytes   uint64
	)
	for _, entry := range reader.File {
		expandedBytes += entry.UncompressedSize64
		if expandedBytes > maxDOCXExpandedBytes {
			return ErrInvalidContent
		}
		switch entry.Name {
		case "[Content_Types].xml":
			hasContentTypes = true
		case "word/document.xml":
			hasDocument = true
		}
	}
	if !hasContentTypes || !hasDocument {
		return ErrInvalidContent
	}
	return nil
}

func objectKey(userID, resumeID string, extension string) string {
	return "resumes/" + userID + "/" + resumeID + "/original" + extension
}
