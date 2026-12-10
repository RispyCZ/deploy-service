# ACR deploy service: design

Status: approved 2026-12-10

## Intent
A push to Azure Container Registry redeploys the matching container on a
single Docker host, with no manual step.

## Approaches
- **Match images in `config.yaml` (picked by the user).** Each service names its image.
- Docker labels on containers: dropped by the user in favour of the config.
- Docker access: Go library (picked). `docker compose` needs a second config
  file; calling the `docker` CLI makes errors harder to handle.

## Config
Each service has `name`, `image` (new, required), `ports`, `environment`.

## Matching
- Only `push` events; everything else is acknowledged and ignored.
- Registry host, repository and tag must match exactly.
- No tag in the config: any pushed tag matches. Events without a tag never match.
- Several services may share an image; all are redeployed.

## Webhook
- `POST /webhook`, `Authorization` header compared with a shared secret.
- Replies `202` and deploys in the background, one deploy at a time per service.
- `GET /healthz` for monitoring.

## Deploy
1. Pull by digest. On failure the running container is untouched.
2. Stop the old container and keep it; start the new one under the service name.
3. If the new one exits within 10 seconds, remove it and start the old one again.
   Otherwise delete the old one.
4. A container of the same name not created by this service is never touched;
   the deploy fails with an error.

Nothing starts at boot; the first matching push creates the container.

## Secrets
Webhook secret and registry login come from environment variables.

## Non-goals
Volumes, networks, health checks, deploy history, UI, zero downtime, multiple hosts.

## Left to the builder
Package layout, logging, how ownership of a container is recorded, how pushes
arriving during a deploy are coalesced.
