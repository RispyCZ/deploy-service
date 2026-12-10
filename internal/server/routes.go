package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/opencontainers/go-digest"

	"github.com/RispyCZ/deploy-service/internal/config"
)

const maxBody = 64 << 10

// webhookEvent holds the fields we use from the ACR payload:
// https://learn.microsoft.com/azure/container-registry/container-registry-webhook-reference
type webhookEvent struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Target struct {
		Digest     string `json:"digest"`
		Repository string `json:"repository"`
		Tag        string `json:"tag"`
	} `json:"target"`
	Request struct {
		Host string `json:"host"`
	} `json:"request"`
}

// NewHandler serves the webhook and health endpoints. enqueue must not block.
func NewHandler(cfg *config.Config, secret string, enqueue func(s config.Service, image string)) http.Handler {
	want := sha256.Sum256([]byte("Bearer " + secret))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /webhook", func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			slog.Warn("webhook rejected: bad authorization", "remote", r.RemoteAddr)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var ev webhookEvent
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&ev); err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		log := slog.With("event", ev.ID, "action", ev.Action, "host", ev.Request.Host,
			"repository", ev.Target.Repository, "tag", ev.Target.Tag)
		if ev.Action != "push" {
			log.Info("event ignored")
			w.WriteHeader(http.StatusAccepted)
			return
		}
		services := cfg.Match(ev.Request.Host, ev.Target.Repository, ev.Target.Tag)
		if len(services) == 0 {
			log.Info("push matches no service")
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if _, err := digest.Parse(ev.Target.Digest); err != nil {
			http.Error(w, "invalid digest", http.StatusBadRequest)
			return
		}
		for _, s := range services {
			host, repo, _, _ := s.ImageParts() // validated by config.Load
			log.Info("deploy queued", "service", s.Name, "digest", ev.Target.Digest)
			enqueue(s, host+"/"+repo+"@"+ev.Target.Digest)
		}
		w.WriteHeader(http.StatusAccepted)
	})
	return mux
}
