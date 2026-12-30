package response

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	apperrors "panlite/internal/pkg/errors"
)

func init() {
	gin.SetMode(gin.TestMode)
	slog.SetDefault(slog.New(slog.NewTextHandler(&strings.Builder{}, nil)))
}

func newTestContext(method, target string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, nil)
	return c, w
}

func TestOKEnvelope(t *testing.T) {
	c, w := newTestContext(http.MethodGet, "/healthz")
	SetRequestID(c, "req_test123")

	OK(c, gin.H{"status": "ok"})

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var body Envelope
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body.Code != 0 || body.Message != "ok" || body.RequestID != "req_test123" {
		t.Fatalf("unexpected envelope: %+v", body)
	}
	data, ok := body.Data.(map[string]any)
	if !ok || data["status"] != "ok" {
		t.Fatalf("unexpected data: %#v", body.Data)
	}
}

func TestFailHidesInternalCause(t *testing.T) {
	c, w := newTestContext(http.MethodGet, "/api/v1/boom")
	SetRequestID(c, "req_fail")

	Fail(c, apperrors.Wrap(apperrors.CodeInternal, http.StatusInternalServerError, "内部错误", errors.New("secret-db-detail")))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret-db-detail") {
		t.Fatalf("response leaked internal error: %s", w.Body.String())
	}
	var body Envelope
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body.Code != apperrors.CodeInternal || body.Message != "内部错误" || body.RequestID != "req_fail" {
		t.Fatalf("unexpected envelope: %+v", body)
	}
	if body.Data != nil {
		t.Fatalf("error data should be null, got %#v", body.Data)
	}
}

func TestFailMapsKnownError(t *testing.T) {
	c, w := newTestContext(http.MethodGet, "/api/v1/files")
	Fail(c, apperrors.ErrFileNotFound)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	var body Envelope
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body.Code != apperrors.CodeFileNotFound {
		t.Fatalf("code = %d, want %d", body.Code, apperrors.CodeFileNotFound)
	}
}

func TestFailWrapsPlainErrorAsInternal(t *testing.T) {
	c, w := newTestContext(http.MethodGet, "/api/v1/boom")
	Fail(c, errors.New("plain secret"))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "plain secret") {
		t.Fatalf("response leaked plain error: %s", w.Body.String())
	}
	var body Envelope
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body.Code != apperrors.CodeInternal {
		t.Fatalf("code = %d, want %d", body.Code, apperrors.CodeInternal)
	}
}
