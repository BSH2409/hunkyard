package server

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"os"

	"github.com/BSH2409/hunkyard/internal/session"
)

type retainPinCaptureRequest struct {
	TargetID     string                `json:"target_id"`
	OriginalFile string                `json:"original_file"`
	Round        int                   `json:"round"`
	Current      session.PinScreenshot `json:"current"`
	DOMAnchor    *session.DOMAnchor    `json:"dom_anchor"`
}

func (s *Server) handleRetainPinCapture(w http.ResponseWriter, r *http.Request, path, id string) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	req, data, ok := readPinCaptureUpload(w, r)
	if !ok {
		return
	}

	filename, err := session.SaveAttachment(s.reviewPath, data)
	if err != nil {
		http.Error(w, "Could not save capture image", http.StatusInternalServerError)
		return
	}
	req.Current.File = filename
	sess := s.session.Load()
	capture, created, ok := sess.RetainPinCapture(path, id, req.TargetID, req.OriginalFile, req.Round, req.DOMAnchor, req.Current)
	if !created {
		if attachment, _, err := session.AttachmentPathFor(s.reviewPath, filename); err == nil {
			_ = os.Remove(attachment)
		}
	}
	if !ok {
		http.Error(w, "The target, viewport, or review round changed. Reopen the comparison.", http.StatusConflict)
		return
	}
	if !created {
		writeJSON(w, capture)
		return
	}
	sess.Notify(SSEEvent{Type: "comments-changed"})
	writeJSONStatus(w, http.StatusCreated, capture)
}

func readPinCaptureUpload(w http.ResponseWriter, r *http.Request) (retainPinCaptureRequest, []byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxAttachmentBytes+(1<<20))
	if err := r.ParseMultipartForm(MaxAttachmentBytes + (1 << 20)); err != nil {
		http.Error(w, "Invalid capture upload", http.StatusBadRequest)
		return retainPinCaptureRequest{}, nil, false
	}
	defer r.MultipartForm.RemoveAll()
	var req retainPinCaptureRequest
	if err := json.Unmarshal([]byte(r.FormValue("capture")), &req); err != nil || req.OriginalFile == "" || req.Round < 1 || req.DOMAnchor == nil {
		http.Error(w, "Invalid capture metadata", http.StatusBadRequest)
		return retainPinCaptureRequest{}, nil, false
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "Missing capture image", http.StatusBadRequest)
		return retainPinCaptureRequest{}, nil, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxAttachmentBytes+1))
	if err != nil || len(data) > MaxAttachmentBytes {
		http.Error(w, "Could not read capture image within the upload limit", http.StatusBadRequest)
		return retainPinCaptureRequest{}, nil, false
	}
	image, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || image.Width != req.Current.Width || image.Height != req.Current.Height {
		http.Error(w, "Capture must be a PNG matching its recorded dimensions", http.StatusBadRequest)
		return retainPinCaptureRequest{}, nil, false
	}

	return req, data, true
}
