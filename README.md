# deploy-service

Redeploys Docker containers on one host when Azure Container Registry (ACR)
reports an image push.

## Configure services

```yaml
services:
  - name: service1                               # container name
    image: myregistry.azurecr.io/service1:latest # which pushes deploy it
    ports:
      - "8080:8080"
    environment:
      - ENV_VAR1=value1
```

A push must match the registry, repository and tag exactly. Leave the tag out to
deploy every pushed tag. The config is read at startup, so restart after editing it.

| Variable | Default | |
|---|---|---|
| `WEBHOOK_SECRET` | required | Secret that webhook calls must send |
| `REGISTRY_USERNAME`, `REGISTRY_PASSWORD` | none | Registry login; all services must then use the same registry |
| `CONFIG_PATH` | `config.yaml` (`/config.yaml` in the image) | |
| `LISTEN_ADDR` | `:8000` | |
| `DOCKER_HOST` | local socket | |

## Run

```sh
cp .env.example .env   # then fill in the values
docker compose up -d --build
```

Access to the Docker socket is equivalent to root on the host. Put the service
behind HTTPS, because the webhook secret is sent with every call.

## Create the ACR webhook

```sh
az acr webhook create --registry myregistry --name deploy --actions push \
  --uri https://deploy.example.com/webhook \
  --headers "Authorization=Bearer $WEBHOOK_SECRET"
```

## How a deploy works

1. Pull the pushed image by digest. If that fails, nothing changes.
2. Rename the old container to `<name>-previous`, create the new one, stop the
   old one and start the new one. The service is down during the switch: usually
   briefly, but up to 10 seconds if the old container ignores SIGTERM.
3. If the new container exits or restarts within 10 seconds, remove it and bring
   the old one back. Otherwise delete the old one.

- The webhook replies `202` before the deploy runs; results are in the log.
- Nothing is started at boot. The first matching push creates the container.
- A container with the same name that deploy-service did not create is never
  touched: the deploy fails until you remove or rename it.
- Deploying an image and settings that are already running does nothing.
- Old images are not deleted. Run `docker image prune -a` now and then.

## Development

| Command | |
|---|---|
| `make run` | Run locally with the values from `.env` |
| `make test` | Run the tests with the race detector |
| `make build` | Build `bin/deploy-service` |
| `make docker-up`, `make docker-down` | Start or stop it with Docker Compose |

```
cmd/api/            entry point: environment variables, startup, shutdown
internal/config/    config.yaml parsing, and matching pushes to services
internal/server/    HTTP server and the webhook route
internal/deploy/    deploy queue, container replacement, Docker client
```
