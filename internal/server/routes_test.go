package server

import (
	"cmp"
	"errors"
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
			h := NewHandler(Options{
				Config:  func() *config.Config { return cfg },
				Secret:  "s3cret",
				Enqueue: func(s config.Service, image string) { got = append(got, s.Name+" "+image) },
			})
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
	NewHandler(Options{Secret: "x"}).ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status %d", rec.Code)
	}
}

func TestRedeploy(t *testing.T) {
	const allowed, proxy = "203.0.113.7:1", "172.18.0.1:1"
	tests := []struct {
		name, method, service, peer, forwarded string
		disabled                               bool
		reloadErr                              error
		status                                 int
		body                                   string
		reloaded, enqueued                     bool
	}{
		{name: "allowed", peer: allowed, status: 202, reloaded: true, enqueued: true},
		{name: "allowed through proxy", peer: proxy, forwarded: "203.0.113.7", status: 202, reloaded: true, enqueued: true},
		{name: "other IP", peer: "198.51.100.9:1", status: 403},
		{name: "spoofed header", peer: proxy, forwarded: "203.0.113.7, 198.51.100.9", status: 403},
		{name: "malformed header", peer: proxy, forwarded: "nope", status: 403},
		{name: "unknown service", service: "nope", peer: allowed, status: 404, reloaded: true},
		{name: "invalid config", peer: allowed, reloadErr: errors.New("bad ports"), status: 500, body: "bad ports", reloaded: true},
		{name: "disabled", peer: allowed, disabled: true, status: 404},
		{name: "POST", method: "POST", peer: allowed, status: 405},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reloaded bool
			var got []string
			o := Options{
				Reload: func() (*config.Config, error) {
					reloaded = true
					return &config.Config{Services: []config.Service{{Name: "web", Environment: []string{"A=new"}}}}, tt.reloadErr
				},
				Enqueue: func(s config.Service, image string) {
					got = append(got, fmt.Sprintf("%s %v %q", s.Name, s.Environment, image))
				},
			}
			var err error
			if o.TrustedProxies, err = ParsePrefixes("172.18.0.1"); err != nil {
				t.Fatal(err)
			}
			if !tt.disabled {
				if o.AllowedIPs, err = ParsePrefixes("203.0.113.7"); err != nil {
					t.Fatal(err)
				}
			}
			req := httptest.NewRequest(cmp.Or(tt.method, "GET"), "/-/redeploy/"+cmp.Or(tt.service, "web"), nil)
			req.RemoteAddr = tt.peer
			if tt.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tt.forwarded)
			}
			rec := httptest.NewRecorder()
			NewHandler(o).ServeHTTP(rec, req)

			if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("got %d %q, want %d %q", rec.Code, rec.Body, tt.status, tt.body)
			}
			if reloaded != tt.reloaded {
				t.Errorf("reloaded %t, want %t", reloaded, tt.reloaded)
			}
			want := ""
			if tt.enqueued {
				want = `web [A=new] ""`
			}
			if strings.Join(got, ",") != want {
				t.Errorf("enqueued %v, want %q", got, want)
			}
		})
	}
}
