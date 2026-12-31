package api

import (
	"context"
	"encoding/base64"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/localsecurity"
)

func desktopMediaCapability(model localmodels.Model) string {
	switch model.Role {
	case "ocr":
		return "ocr"
	case "transcription":
		return "transcribe"
	case "text_to_image":
		return "image"
	default:
		return ""
	}
}

func (s *Server) desktopOCR(w http.ResponseWriter, r *http.Request, grant localsecurity.DesktopGrant) {
	s.desktopProcessFile(w, r, grant, "ocr")
}

func (s *Server) desktopTranscribe(w http.ResponseWriter, r *http.Request, grant localsecurity.DesktopGrant) {
	s.desktopProcessFile(w, r, grant, "transcribe")
}

type desktopMediaFile struct {
	Model    string `json:"model_id"`
	Name     string `json:"name"`
	Data     string `json:"data_base64"`
	Language string `json:"language,omitempty"`
}

// The caller supplies the bytes. Only the file extension is needed by the
// worker, which validates the actual image, document or audio format.
func (file desktopMediaFile) input(capability string) (documents.Input, bool) {
	if !desktopFilename(file.Name) {
		return documents.Input{}, false
	}
	ext := strings.ToLower(path.Ext(file.Name))
	limit := documents.MaxFileBytes
	switch capability {
	case "ocr":
		if file.Language != "" || (ext != ".pdf" && ext != ".png" && ext != ".jpg" && ext != ".jpeg") {
			return documents.Input{}, false
		}
	case "transcribe":
		limit = localmodels.MaxProcessingAudioBytes
		switch ext {
		case ".wav", ".m4a", ".mp3", ".aac", ".aiff", ".caf", ".flac":
		default:
			return documents.Input{}, false
		}
		switch file.Language {
		case "", "zh", "ja", "en":
		default:
			return documents.Input{}, false
		}
	default:
		return documents.Input{}, false
	}
	data, ok := desktopFileBytes(file.Data, limit)
	return documents.Input{Name: "input" + ext, Data: data}, ok
}

// Some JSON encoders escape every slash in the base64 data. Allow for that
// expansion and the file metadata, including a search query.
func desktopFileJSONLimit(limit int) int64 {
	return int64(2*base64.StdEncoding.EncodedLen(limit) + 8<<10)
}

func desktopFileBytes(encoded string, limit int) ([]byte, bool) {
	if encoded == "" || len(encoded) > base64.StdEncoding.EncodedLen(limit) || strings.ContainsAny(encoded, "\r\n") {
		return nil, false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) > limit {
		return nil, false
	}
	return data, true
}

func (s *Server) desktopProcessFile(w http.ResponseWriter, r *http.Request, grant localsecurity.DesktopGrant, capability string) {
	limit := documents.MaxFileBytes
	if capability == "transcribe" {
		limit = localmodels.MaxProcessingAudioBytes
	}
	var file desktopMediaFile
	if !desktopJSON(w, r, desktopFileJSONLimit(limit), &file) {
		writeError(w, 400, "invalid_file", "Send one file and its name within the size limit.")
		return
	}
	input, ok := file.input(capability)
	if !ok {
		writeError(w, 400, "invalid_file", "Check the file name, format, size and language.")
		return
	}
	if !s.requireDesktopModel(w, r, grant, file.Model, capability) {
		return
	}
	service, ok := s.chat.(localFileProcessor)
	if !ok {
		writeError(w, 503, "unavailable", "Local file processing is unavailable.")
		return
	}
	result, err := service.ProcessLocalFile(r.Context(), file.Model, input, file.Language)
	desktopToolReply(w, r, grant, map[string]string{"text": result.Text}, err)
}

func (s *Server) desktopImage(w http.ResponseWriter, r *http.Request, grant localsecurity.DesktopGrant) {
	var input struct {
		Model  string `json:"model_id"`
		Prompt string `json:"prompt"`
	}
	if !desktopJSON(w, r, 16<<10, &input) || strings.TrimSpace(input.Prompt) == "" || strings.ContainsRune(input.Prompt, 0) || utf8.RuneCountInString(input.Prompt) > 1000 {
		writeError(w, 400, "invalid_prompt", "Enter an image description of up to 1,000 characters.")
		return
	}
	if !s.requireDesktopModel(w, r, grant, input.Model, "image") {
		return
	}
	service, ok := s.chat.(interface {
		GenerateLocalImage(context.Context, string, string) ([]byte, error)
	})
	if !ok {
		writeError(w, 503, "unavailable", "Local image generation is unavailable.")
		return
	}
	png, err := service.GenerateLocalImage(r.Context(), input.Model, input.Prompt)
	desktopToolReply(w, r, grant, map[string][]byte{"png_base64": png}, err)
}

func desktopToolReply(w http.ResponseWriter, r *http.Request, grant localsecurity.DesktopGrant, result any, err error) {
	if !desktopRequestActive(w, r, grant) {
		return
	}
	if err != nil {
		writeError(w, 502, "processing_failed", "The local model could not process this input.")
		return
	}
	writeJSON(w, 200, result)
}
