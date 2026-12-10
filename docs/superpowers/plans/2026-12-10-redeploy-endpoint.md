# Redeploy Endpoint Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `GET /-/redeploy/{service}` applies edited `config.yaml` settings to a managed service without a new push.

**Architecture:** An empty image passed through the existing queue and deployer means "keep the current container's image". A config store holds the active config and swaps it on reload. The server gets the new route and a caller IP check.

**Tech Stack:** Go 1.27, standard library (`net/netip`, `net/http`), existing dependencies only.

**Spec:** `docs/superpowers/specs/2026-12-10-redeploy-endpoint-design.md`

## Global Constraints

- No new dependencies.
- Statuses: `202` queued, `403` IP not allowed, `404` unknown service or endpoint disabled, `500` invalid config with the reason in the body.
- The IP check comes before anything else, including the config reload.
- `REDEPLOY_ALLOWED_IPS` empty: endpoint disabled. Invalid `REDEPLOY_ALLOWED_IPS` or `TRUSTED_PROXIES`: startup fails.
- The image default `CONFIG_PATH=/config.yaml` in `Dockerfile` does not change.
- Webhook behaviour does not change, except that it uses the active config.
- Work on branch `redeploy-endpoint`. Run `make test` before every commit.

## Review Focus

- A caller sends its own `X-Forwarded-For` with an allowed IP through the proxy: must get `403` (Task 4).
- A proxy writes `IP:port` in `X-Forwarded-For`, as Azure Application Gateway does: the port is ignored (Task 4).
- The peer address is IPv4-mapped (`::ffff:203.0.113.7`): must match the rule `203.0.113.7` (Task 4).
- The edited config moves every service to another registry while a login is set: reload must fail, since the old login would go there (Task 3).
- The container was stopped by hand and its settings are unchanged: a redeploy starts it again (Task 1).

## Tasks

### Task 1: Deploy with the current image

**Files:** Modify `internal/deploy/deploy.go`; test `internal/deploy/deploy_test.go`

**Interfaces:**
- Produces: `Deployer.Deploy(ctx, s config.Service, image string) error`, where `image == ""` means the image of the service's current container.

- [ ] **Step 1: Write failing tests** using the existing `fakeDocker`. Start each from a container made by a normal `Deploy` of `reg.azurecr.io/app@<digest>`:
  - `TestRedeployKeepsImageAndAppliesEnvironment`: change `Environment`, deploy `""`. The new container has the same `Config.Image` and the new `Env`.
  - `TestRedeployUnchangedDoesNothing`: deploy `""` again. No further `calls`.
  - `TestRedeployStartsStoppedContainer`: set `running = false`, deploy `""`. A container named after the service is running.
  - `TestRedeployWithoutContainer`: the error contains `needs a first push`, and nothing is pulled.
  - `TestRedeployOtherRepository`: change `Image` to `reg.azurecr.io/other:latest`, then to `other.azurecr.io/app:latest`. The error contains `wait for a push`, and the old container still runs.
- [ ] **Step 2:** `go test ./internal/deploy -run Redeploy` → FAIL.
- [ ] **Step 3: Implement** `currentImage(s config.Service, old *container.InspectResponse) (string, error)` and call it in `Deploy` after `recover` and `inspectOwned`, before `containerOptions`. It returns `old.Config.Image`. Compare registry (case-insensitive) and repository with `s.ImageParts()`, parsing the old image with `reference.ParseNormalizedNamed`.
- [ ] **Step 4:** `make test` → PASS.
- [ ] **Step 5: Commit** `feat: redeploy a service with its current image`

### Task 2: Queue pushes and redeploys together

**Files:** Modify `internal/deploy/queue.go`; test `internal/deploy/queue_test.go`

**Interfaces:**
- Produces: `Queue.Enqueue(s config.Service, image string)`, unchanged signature. `image == ""` is a redeploy. The deploy callback receives the service from the newest call.

- [ ] **Step 1: Write failing tests.** Each blocks the first deploy (image `"1"`), queues more calls, releases it, and checks what the callback received second:
  - `TestQueueUsesNewestSettings`: queue `"2"` with `Environment: ["A=new"]`. It receives `"2"` with `A=new`.
  - `TestQueueRedeployKeepsWaitingPush`: queue `"2"`, then `""` with `A=new`. It receives `"2"` with `A=new`.
  - `TestQueuePushReplacesWaitingRedeploy`: queue `""`, then `"2"`. It receives `"2"`.
- [ ] **Step 2:** `go test ./internal/deploy -run Queue` → FAIL.
- [ ] **Step 3: Implement** by making `pending` a `map[string]*job`, with `type job struct { service config.Service; image string }`. Update the comment on `Queue`.
- [ ] **Step 4:** `make test` → PASS.
- [ ] **Step 5: Commit** `feat: queue redeploys without undoing pushes`

### Task 3: Reloadable config

**Files:** Create `internal/config/store.go`, `internal/config/store_test.go`; modify `internal/deploy/docker.go`; test `internal/deploy/docker_test.go`

**Interfaces:**
- Produces:
  - `config.NewStore(path string, cfg *Config, check func(*Config) error) *Store`
  - `(*Store).Current() *Config`
  - `(*Store).Reload() (*Config, error)`: loads, runs `check`, then swaps. On error the old config stays active. Safe for concurrent use; reloads run one at a time, so an older read cannot overwrite a newer one.
  - `(*Config).Service(name string) (Service, bool)`
  - `(*deploy.Client).CheckConfig(cfg *config.Config) error`: without a login always nil; with one, every service must use the registry the login was given for at startup.

- [ ] **Step 1: Write failing tests:**
  - `TestStoreReload`: rewrite the file, `Reload`. `Current()` returns the new environment.
  - `TestStoreReloadKeepsOldConfig`: once with invalid YAML, once with a `check` that fails. `Reload` returns an error and `Current()` is the old pointer.
  - `TestCheckConfig`: login for `a.azurecr.io`. Same registry → nil; one service elsewhere → error; all services on `b.azurecr.io` → error; no login and `b.azurecr.io` → nil.
- [ ] **Step 2:** `go test ./internal/config ./internal/deploy` → FAIL.
- [ ] **Step 3: Implement.** `Client` keeps the registry host next to `registryAuth`. The `CheckConfig` error says to restart deploy-service to change registry.
- [ ] **Step 4:** `make test` → PASS.
- [ ] **Step 5: Commit** `feat: reload the config at runtime`

### Task 4: Caller IP

**Files:** Create `internal/server/clientip.go`, `internal/server/clientip_test.go`

**Interfaces:**
- Produces:
  - `ParsePrefixes(list string) ([]netip.Prefix, error)`: comma-separated IPs or CIDR ranges. Spaces and empty entries are ignored; a single IP becomes a full-length prefix.
  - `clientIP(r *http.Request, trusted []netip.Prefix) (netip.Addr, error)`
  - `contains(prefixes []netip.Prefix, ip netip.Addr) bool`

- [ ] **Step 1: Write failing tests.** `TestParsePrefixes`: `""` → none; `"203.0.113.7, 10.0.0.0/8,2001:db8::/32"` → 3; `"nope"`, `"10.0.0.0/99"` → error. `TestClientIP`, with trusted `172.18.0.1` and `10.0.0.0/8`:

| Peer | `X-Forwarded-For` | Result |
|---|---|---|
| `203.0.113.7:1` | none | `203.0.113.7` |
| `[::ffff:203.0.113.7]:1` | none | `203.0.113.7` |
| `198.51.100.9:1` | `203.0.113.7` | `198.51.100.9` |
| `172.18.0.1:1` | `203.0.113.7` | `203.0.113.7` |
| `172.18.0.1:1` | `203.0.113.7, 198.51.100.9` | `198.51.100.9` |
| `172.18.0.1:1` | `203.0.113.7`, then a second header `198.51.100.9` | `198.51.100.9` |
| `172.18.0.1:1` | `203.0.113.7, 10.0.0.5` | `203.0.113.7` |
| `172.18.0.1:1` | `203.0.113.7:5000` | `203.0.113.7` |
| `172.18.0.1:1` | none | `172.18.0.1` |
| `172.18.0.1:1` | `nope` | error |

- [ ] **Step 2:** `go test ./internal/server` → FAIL.
- [ ] **Step 3: Implement.** Normalise every address with `Unmap()` and `WithZone("")`. Walk the header from right to left and stop at the first untrusted address; if all are trusted, use the leftmost.
- [ ] **Step 4:** `make test` → PASS.
- [ ] **Step 5: Commit** `feat: find the caller's IP behind trusted proxies`

### Task 5: Endpoint, wiring and docs

**Files:** Modify `internal/server/routes.go`, `internal/server/server.go`, `cmd/api/main.go`, `docker-compose.yml`, `Makefile`, `.env.example`, `README.md`; move `config.yaml` to `config/config.yaml`; test `internal/server/routes_test.go`

**Interfaces:**
- Consumes: everything produced by Tasks 1–4.
- Produces: `server.New(addr string, o Options) *http.Server`, `NewHandler(o Options) http.Handler`, and:

```go
type Options struct {
	Config         func() *config.Config          // active config
	Reload         func() (*config.Config, error) // re-reads it
	Secret         string
	Enqueue        func(s config.Service, image string) // must not block; "" keeps the current image
	AllowedIPs     []netip.Prefix                 // may redeploy; none disables the endpoint
	TrustedProxies []netip.Prefix
}
```

- [ ] **Step 1: Write the failing test** `TestRedeploy`, and adapt the existing tests to `Options`. Allowed `203.0.113.7`, trusted `172.18.0.1`, `Reload` returns a config with `web` and `A=new`:
  - Allowed IP, `web` → `202`, enqueued once with image `""` and `A=new`.
  - Allowed IP through the trusted proxy → `202`.
  - Other IP, and a spoofed `203.0.113.7, 198.51.100.9` through the proxy → `403`, `Reload` not called.
  - Malformed `X-Forwarded-For` from the proxy → `403`.
  - Service `nope` → `404`, nothing enqueued.
  - `Reload` fails with `bad ports` → `500`, body contains `bad ports`, nothing enqueued.
  - No `AllowedIPs` → `404`, `Reload` not called.
  - `POST` → `405`.
- [ ] **Step 2:** `go test ./internal/server` → FAIL.
- [ ] **Step 3: Implement the route.** Register `GET /-/redeploy/{service}` only if `AllowedIPs` is not empty. Log rejected calls with the caller's IP, as the webhook does. The webhook calls `o.Config()` once per request.
- [ ] **Step 4: Wire `main.go`.** Order: `config.Load`, `deploy.NewClient`, `config.NewStore(path, cfg, docker.CheckConfig)`. Parse both variables with `ParsePrefixes` and name the variable in the error. Log the image as `current` when it is empty.
- [ ] **Step 5: Move the config.** `git mv config.yaml config/config.yaml`. In Compose, mount `./config:/config:ro` and set `CONFIG_PATH: /config/config.yaml`, `REDEPLOY_ALLOWED_IPS: ${REDEPLOY_ALLOWED_IPS:-}` and `TRUSTED_PROXIES: ${TRUSTED_PROXIES:-}`. `make run` uses `config/config.yaml` unless `CONFIG_PATH` is set. Add both new variables to `.env.example`.
- [ ] **Step 6: Update the README:** a "Change settings without a push" section (edit, call, statuses, same image, only the named service), both variables, the proxy and `127.0.0.1:8000:8000` advice, the one-time file move, and the sentence "The config is read at startup, so restart after editing it", which is no longer true.
- [ ] **Step 7:** `make test` → PASS; `docker compose config` with `WEBHOOK_SECRET=x` → valid.
- [ ] **Step 8: Try it for real** against local Docker and a throwaway local registry, as was done for the first version: push, edit a variable by replacing the file, call the endpoint. The container has the new variable and the same image, and a later push keeps the variable. Remove everything the test created.
- [ ] **Step 9: Commit** `feat: add the redeploy endpoint`
