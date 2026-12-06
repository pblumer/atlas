package httpapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestLimitBodyAnswersTooLarge: a body read past its ceiling is answered 413 naming
// the ceiling, and any other read error is left to the handler.
func TestLimitBodyAnswersTooLarge(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/x", strings.NewReader(strings.Repeat("a", 64)))
	_, err := io.ReadAll(LimitBody(w, r, 16))
	if err == nil {
		t.Fatal("reading past the ceiling did not fail")
	}
	if !BodyTooLarge(w, err) {
		t.Fatalf("BodyTooLarge(%v) = false, want true", err)
	}
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "16 bytes") {
		t.Fatalf("answer = %d %s, want 413 naming 16 bytes", w.Code, w.Body.String())
	}

	other := httptest.NewRecorder()
	if BodyTooLarge(other, errors.New("connection reset")) || other.Code != http.StatusOK || other.Body.Len() != 0 {
		t.Fatal("an unrelated read error was answered as too large")
	}
	small := httptest.NewRequest(http.MethodPut, "/x", strings.NewReader("ok"))
	if b, err := io.ReadAll(LimitBody(httptest.NewRecorder(), small, 16)); err != nil || string(b) != "ok" {
		t.Fatalf("a body under the ceiling = %q %v, want ok", b, err)
	}
}
