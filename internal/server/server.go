// Package server receives the registry webhooks and redeploy requests.
package server

import (
	"net/http"
	"net/netip"
	"time"

	"github.com/RispyCZ/deploy-service/internal/config"
)

type Options struct {
	Config  func() *config.Config                // active config
	Reload  func() (*config.Config, error)       // re-reads it
	Secret  string                               // webhook calls must send it
	Enqueue func(s config.Service, image string) // must not block; an empty image keeps the current one

	AllowedIPs     []netip.Prefix // may redeploy; none disables the endpoint
	TrustedProxies []netip.Prefix // their X-Forwarded-For is believed
}

// New returns a configured server that has not been started.
func New(addr string, o Options) *http.Server {
	return &http.Server{
		Addr:        addr,
		Handler:     NewHandler(o),
		ReadTimeout: 10 * time.Second,
	}
}
