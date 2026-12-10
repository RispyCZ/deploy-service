// Package server receives the registry webhooks.
package server

import (
	"net/http"
	"time"

	"github.com/RispyCZ/deploy-service/internal/config"
)

// New returns a configured server that has not been started.
func New(addr string, cfg *config.Config, secret string, enqueue func(s config.Service, image string)) *http.Server {
	return &http.Server{
		Addr:        addr,
		Handler:     NewHandler(cfg, secret, enqueue),
		ReadTimeout: 10 * time.Second,
	}
}
