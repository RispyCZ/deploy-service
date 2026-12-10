// Command deploy-service redeploys Docker containers when Azure Container
// Registry reports an image push.
package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/RispyCZ/deploy-service/internal/config"
	"github.com/RispyCZ/deploy-service/internal/deploy"
	"github.com/RispyCZ/deploy-service/internal/server"
)

const (
	deployTimeout = 15 * time.Minute // mostly for the pull
	watchTime     = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	secret := os.Getenv("WEBHOOK_SECRET")
	if secret == "" {
		return errors.New("WEBHOOK_SECRET is not set")
	}
	cfg, err := config.Load(cmp.Or(os.Getenv("CONFIG_PATH"), "config.yaml"))
	if err != nil {
		return err
	}
	docker, err := deploy.NewClient(cfg, os.Getenv("REGISTRY_USERNAME"), os.Getenv("REGISTRY_PASSWORD"))
	if err != nil {
		return err
	}
	defer docker.Close()

	deployer := &deploy.Deployer{Docker: docker, Watch: watchTime}
	queue := deploy.NewQueue(func(s config.Service, image string) {
		ctx, cancel := context.WithTimeout(context.Background(), deployTimeout)
		defer cancel()
		log := slog.With("service", s.Name, "image", image)
		log.Info("deploy started")
		if err := deployer.Deploy(ctx, s, image); err != nil {
			log.Error("deploy failed", "error", err)
			return
		}
		log.Info("deploy finished")
	})

	srv := server.New(cmp.Or(os.Getenv("LISTEN_ADDR"), ":8000"), cfg, secret, queue.Enqueue)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("listening", "addr", srv.Addr, "services", len(cfg.Services))

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	stop() // a second signal kills the process
	slog.Info("shutting down, waiting for running deploys")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	queue.Wait()
	return err
}
