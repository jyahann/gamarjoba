package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthLive(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	response := httptest.NewRecorder()

	NewHealthHandler("api", func(context.Context) error { return nil }).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	assertHealthResponse(t, response, "ok", "api")
}

func TestHealthReady(t *testing.T) {
	tests := []struct {
		name       string
		readyError error
		wantStatus int
		wantState  string
	}{
		{name: "database available", readyError: nil, wantStatus: http.StatusOK, wantState: "ok"},
		{name: "database unavailable", readyError: errors.New("unavailable"), wantStatus: http.StatusServiceUnavailable, wantState: "not_ready"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
			response := httptest.NewRecorder()

			NewHealthHandler("api", func(context.Context) error { return tt.readyError }).ServeHTTP(response, request)

			if response.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, tt.wantStatus)
			}
			assertHealthResponse(t, response, tt.wantState, "api")
		})
	}
}

func assertHealthResponse(t *testing.T, response *httptest.ResponseRecorder, wantStatus, wantService string) {
	t.Helper()

	var body map[string]string
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["status"] != wantStatus {
		t.Errorf("body status = %q, want %q", body["status"], wantStatus)
	}
	if body["service"] != wantService {
		t.Errorf("body service = %q, want %q", body["service"], wantService)
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
}
