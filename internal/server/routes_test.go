package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RispyCZ/deploy-service/internal/config"
)

const testDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func event(action, tag, digest string) string {
	return fmt.Sprintf(`{"id":"1","timestamp":"2023-11-17T16:52:01.343145347Z","action":%q,
		"target":{"mediaType":"application/vnd.docker.distribution.manifest.v2+json","size":524,
		"digest":%q,"length":524,"repository":"app","tag":%q},
		"request":{"id":"2","host":"reg.azurecr.io","method":"PUT","useragent":"docker"}}`, action, digest, tag)
}

func TestWebhook(t *testing.T) {
	const auth = "Bearer s3cret"
	tests := []struct {
		name, method, auth, body string
		status                   int
		deployed                 bool
	}{
		{"push", "POST", auth, event("push", "latest", testDigest), 202, true},
		{"other tag", "POST", auth, event("push", "dev", testDigest), 202, false},
		{"delete", "POST", auth, event("delete", "", testDigest), 202, false},
		{"ping", "POST", auth, `{"id":"1","action":"ping"}`, 202, false},
		{"no auth", "POST", "", event("push", "latest", testDigest), 401, false},
		{"wrong auth", "POST", "Bearer nope", event("push", "latest", testDigest), 401, false},
		{"invalid JSON", "POST", auth, `{`, 400, false},
		{"invalid digest", "POST", auth, event("push", "latest", "latest"), 400, false},
		{"too large", "POST", auth, `{"id":"` + strings.Repeat("x", maxBody) + `"}`, 400, false},
		{"GET", "GET", auth, "", 405, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{Services: []config.Service{{Name: "web", Image: "reg.azurecr.io/app:latest"}}}
			var got []string
			h := NewHandler(cfg, "s3cret", func(s config.Service, image string) { got = append(got, s.Name+" "+image) })
			req := httptest.NewRequest(tt.method, "/webhook", strings.NewReader(tt.body))
			req.Header.Set("Authorization", tt.auth)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.status {
				t.Errorf("status %d, want %d", rec.Code, tt.status)
			}
			want := ""
			if tt.deployed {
				want = "web reg.azurecr.io/app@" + testDigest
			}
			if strings.Join(got, ",") != want {
				t.Errorf("enqueued %v, want %q", got, want)
			}
		})
	}
}

func TestHealthz(t *testing.T) {
	rec := httptest.NewRecorder()
	NewHandler(&config.Config{}, "x", nil).ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status %d", rec.Code)
	}
}
