package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxRenderBytes             int64 = 64 << 20
	maxRenderErrorBytes        int64 = 4 << 10
	maxRenderTimeoutMs         int64 = 300000
	contentTypePNG                   = "image/png"
	contentTypeSVG                   = "image/svg+xml"
	headerRenderWidth                = "X-Excaly-Width"
	headerRenderHeight               = "X-Excaly-Height"
	renderGoneMessage                = "render request is no longer active"
	renderInvalidBodyMessage         = "invalid request body"
	renderInvalidResultMessage       = "invalid render result"
)

type renderOptions struct {
	Format     string   `json:"format"`
	Frame      *string  `json:"frame,omitempty"`
	ElementIDs []string `json:"elementIds,omitempty"`
	Scale      float64  `json:"scale"`
	Background string   `json:"background"`
}

type renderControlRequest struct {
	Scene     json.RawMessage `json:"scene"`
	Options   renderOptions   `json:"options"`
	TimeoutMs *int64          `json:"timeoutMs"`
}

type renderInput struct {
	Scene   json.RawMessage `json:"scene"`
	Options renderOptions   `json:"options"`
}

func (s *Server) renderLimit() int64 {
	return min(maxRenderBytes, s.cfg.maxBodyBytes)
}

func (s *Server) handleControlRender(w http.ResponseWriter, r *http.Request) {
	if !hasMediaType(r, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.renderLimit())
	var req renderControlRequest
	if status, msg := decodeSingleJSON(r.Body, &req); status != 0 {
		writeError(w, status, msg)
		return
	}
	if msg := validateRenderRequest(&req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	payload, err := json.Marshal(renderInput{Scene: req.Scene, Options: req.Options})
	if err != nil {
		writeError(w, http.StatusBadRequest, renderInvalidBodyMessage)
		return
	}
	contentType, _ := renderContentType(req.Options.Format)
	deadline := time.Now().Add(time.Duration(*req.TimeoutMs) * time.Millisecond)

	job, err := s.render.enqueue(payload, contentType, deadline)
	if err != nil {
		s.writeRenderFailure(w, err)
		return
	}
	res, err := s.render.wait(r.Context(), job)
	if err != nil {
		return
	}
	if res.err != nil {
		writeJSON(w, res.err.status(), res.err)
		return
	}
	header := w.Header()
	header.Set("Content-Type", res.image.ContentType)
	header.Set("Content-Length", strconv.Itoa(len(res.image.Data)))
	header.Set(headerRenderWidth, res.image.Width)
	header.Set(headerRenderHeight, res.image.Height)
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res.image.Data)
}

func (s *Server) writeRenderFailure(w http.ResponseWriter, err error) {
	if re, ok := errors.AsType[*renderError](err); ok {
		writeJSON(w, re.status(), re)
		return
	}
	s.cfg.logger.Error("start render", "error", err)
	writeError(w, http.StatusInternalServerError, "failed to start render")
}

func validateRenderRequest(req *renderControlRequest) string {
	if req.TimeoutMs == nil || *req.TimeoutMs < 1 || *req.TimeoutMs > maxRenderTimeoutMs {
		return "timeoutMs must be an integer from 1 to 300000"
	}
	var shape struct {
		Elements json.RawMessage `json:"elements"`
	}
	scene := bytes.TrimSpace(req.Scene)
	if len(scene) == 0 || scene[0] != '{' || json.Unmarshal(scene, &shape) != nil ||
		len(shape.Elements) == 0 || shape.Elements[0] != '[' {
		return "scene must be an object with an elements array"
	}
	opts := &req.Options
	if opts.Format != "png" && opts.Format != "svg" {
		return "format must be png or svg"
	}
	if math.IsNaN(opts.Scale) || math.IsInf(opts.Scale, 0) || opts.Scale <= 0 {
		return "scale must be a finite positive number"
	}
	if opts.Background != "scene" && opts.Background != "transparent" {
		return "background must be scene or transparent"
	}
	if opts.Frame != nil && strings.TrimSpace(*opts.Frame) == "" {
		return "frame must not be blank"
	}
	if opts.Frame != nil && len(opts.ElementIDs) > 0 {
		return "frame and elementIds cannot be combined"
	}
	if slicesContainsEmpty(opts.ElementIDs) {
		return "elementIds must not contain empty IDs"
	}
	return ""
}

func slicesContainsEmpty(ids []string) bool {
	for _, id := range ids {
		if id == "" {
			return true
		}
	}
	return false
}

func renderContentType(format string) (string, bool) {
	switch format {
	case "png":
		return contentTypePNG, true
	case "svg":
		return contentTypeSVG, true
	default:
		return "", false
	}
}

func writeRenderInput(w http.ResponseWriter, payload []byte) {
	header := w.Header()
	header.Set("Content-Type", "application/json; charset=utf-8")
	header.Set("Content-Length", strconv.Itoa(len(payload)))
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func writeRenderNoContent(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRenderInput(w http.ResponseWriter, r *http.Request) {
	payload, ok := s.render.input(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusGone, renderGoneMessage)
		return
	}
	writeRenderInput(w, payload)
}

func (s *Server) handleRenderResult(w http.ResponseWriter, r *http.Request) {
	job, ok := s.render.reserveResult(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusGone, renderGoneMessage)
		return
	}
	stop := bindReadDeadline(w, job.deadline, job.done)
	status, res, msg := decodeRenderResult(w, r, job.contentType, s.renderLimit(), func() {
		s.render.finish(job, renderResult{err: errRenderTimeout})
	})
	stop()
	if msg != "" {
		if s.render.finish(job, renderResult{err: &renderError{Code: "invalid_result", Message: renderInvalidResultMessage + ": " + msg}}) {
			writeError(w, status, msg)
		} else {
			writeError(w, http.StatusGone, renderGoneMessage)
		}
		return
	}
	if !s.render.finish(job, res) {
		writeError(w, http.StatusGone, renderGoneMessage)
		return
	}
	writeRenderNoContent(w)
}

func decodeRenderResult(
	w http.ResponseWriter,
	r *http.Request,
	wantContentType string,
	maxImageBytes int64,
	onTimeout func(),
) (int, renderResult, string) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch {
	case err == nil && mediaType == "application/json":
		return readRenderFailure(w, r)
	case err == nil && mediaType == wantContentType:
		return readRenderImage(w, r, wantContentType, maxImageBytes, onTimeout)
	default:
		return http.StatusUnsupportedMediaType, renderResult{}, "content type must be " + wantContentType + " or application/json"
	}
}

func readRenderFailure(w http.ResponseWriter, r *http.Request) (int, renderResult, string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRenderErrorBytes)
	var body struct {
		Error string `json:"error"`
	}
	if status, msg := decodeSingleJSON(r.Body, &body); status != 0 {
		return status, renderResult{}, msg
	}
	if strings.TrimSpace(body.Error) == "" {
		return http.StatusBadRequest, renderResult{}, "error message is required"
	}
	return 0, renderResult{err: &renderError{Code: "export_failed", Message: body.Error}}, ""
}

func readRenderImage(
	w http.ResponseWriter,
	r *http.Request,
	wantContentType string,
	maxImageBytes int64,
	onTimeout func(),
) (int, renderResult, string) {
	width, height := r.Header.Get(headerRenderWidth), r.Header.Get(headerRenderHeight)
	if !positiveNumber(width) || !positiveNumber(height) {
		return http.StatusBadRequest, renderResult{}, headerRenderWidth + " and " + headerRenderHeight + " must be positive numbers"
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImageBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return http.StatusRequestEntityTooLarge, renderResult{}, "image too large"
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			// The read deadline equals the job deadline; settle as timeout here so the wait timer cannot lose the race to invalid_result.
			if onTimeout != nil {
				onTimeout()
			}
			return http.StatusGone, renderResult{}, renderGoneMessage
		}
		return http.StatusBadRequest, renderResult{}, "incomplete image body"
	}
	if len(data) == 0 {
		return http.StatusBadRequest, renderResult{}, "image body is empty"
	}
	return 0, renderResult{image: renderImage{ContentType: wantContentType, Width: width, Height: height, Data: data}}, ""
}

func positiveNumber(s string) bool {
	v, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0
}

// bindReadDeadline bounds the upload by deadline and aborts it once done closes.
func bindReadDeadline(w http.ResponseWriter, deadline time.Time, done <-chan struct{}) (stop func()) {
	rc := http.NewResponseController(w)
	if !deadline.IsZero() {
		_ = rc.SetReadDeadline(deadline)
	}
	quit, exited := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-done:
			_ = rc.SetReadDeadline(time.Now())
		case <-quit:
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(quit)
			<-exited
			if !deadline.IsZero() {
				_ = rc.SetReadDeadline(time.Time{})
			}
		})
	}
}

func hasMediaType(r *http.Request, want string) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == want
}

func decodeSingleJSON(body io.Reader, dst any) (int, string) {
	dec := json.NewDecoder(body)
	fail := func(err error) (int, string) {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return http.StatusRequestEntityTooLarge, "request body too large"
		}
		return http.StatusBadRequest, renderInvalidBodyMessage
	}
	if err := dec.Decode(dst); err != nil {
		return fail(err)
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return fail(err)
		}
		return http.StatusBadRequest, "unexpected data after request body"
	}
	return 0, ""
}
