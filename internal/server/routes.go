package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/opencontainers/go-digest"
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

// NewHandler serves the webhook, redeploy and health endpoints.
func NewHandler(o Options) http.Handler {
	want := sha256.Sum256([]byte("Bearer " + o.Secret))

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
		services := o.Config().Match(ev.Request.Host, ev.Target.Repository, ev.Target.Tag)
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
			o.Enqueue(s, host+"/"+repo+"@"+ev.Target.Digest)
		}
		w.WriteHeader(http.StatusAccepted)
	})
	if len(o.AllowedIPs) > 0 {
		mux.HandleFunc("GET /-/redeploy/{service}", o.redeploy)
	}
	return mux
}

// redeploy applies the edited config to one service.
func (o Options) redeploy(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("service")
	ip, err := clientIP(r, o.TrustedProxies)
	if err != nil || !contains(o.AllowedIPs, ip) {
		slog.Warn("redeploy rejected: IP not allowed", "service", name, "ip", ip, "remote", r.RemoteAddr, "error", err)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	cfg, err := o.Reload()
	if err != nil {
		slog.Error("redeploy rejected: invalid config", "service", name, "ip", ip, "error", err)
		http.Error(w, "invalid config: "+err.Error(), http.StatusInternalServerError)
		return
	}
	s, ok := cfg.Service(name)
	if !ok {
		http.Error(w, "no such service in the config", http.StatusNotFound)
		return
	}
	slog.Info("redeploy queued", "service", name, "ip", ip)
	o.Enqueue(s, "")
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintf(w, "redeploy of %s queued, see the log for the result\n", name)
}
