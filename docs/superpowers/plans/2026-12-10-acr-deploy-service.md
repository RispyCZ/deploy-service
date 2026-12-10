# ACR deploy service: implementation plan

**Goal:** redeploy Docker containers when ACR reports an image push.
**Spec:** `docs/superpowers/specs/2026-12-10-acr-deploy-service-design.md`
**Stack:** Go, `moby/moby/client`, `distribution/reference`, `go-connections/nat`, `yaml.v3`. One flat `main` package.
**Execution:** inline, test first.

## Tasks

- [x] **1. Config** (`config.go`): `LoadConfig(path) (*Config, error)`, `(*Config).Match(host, repo, tag) []Service`.
  Rejects unknown fields, duplicate or invalid names, images without a registry host or with a digest, bad ports, env entries without `=`.
- [x] **2. Webhook** (`webhook.go`): `NewHandler(cfg, secret, enqueue func(Service, string)) http.Handler`.
  `Authorization: Bearer <secret>`, 64 KiB body limit, image passed on as `host/repo@digest`.
- [x] **3. Queue** (`queue.go`): `Queue.Enqueue(Service, image)`, `Queue.Wait()`.
  One deploy at a time per service; a push during a deploy waits, and only the newest waiting push runs.
- [x] **4. Deployer** (`deploy.go`): `Deployer.Deploy(ctx, Service, image) error`.
  Order: pull, check ownership, rename old to `<name>-previous`, create new, stop old, start new, watch, delete old.
  Ownership and a config hash are stored as container labels.
- [x] **5. Main, Dockerfile, README, sample config**, then an end-to-end run against real Docker and a local registry.

## Review focus
- The same image pushed under two tags: the second push must not restart the container.
- Crash-looping image under a restart policy: must count as failed and roll back.
- Deploy fails because its timeout expired: rollback must still run.
- Service killed mid-deploy: the next deploy must recover from the leftover `<name>-previous`.
- Cosign signature tags (`sha256-….sig`) with any-tag matching: must be ignored.
