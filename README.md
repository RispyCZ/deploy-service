# deploy-service

Redeploys Docker containers on one host when Azure Container Registry (ACR)
reports an image push.

## Configure services

Services are listed in `config/config.yaml`:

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
deploy every pushed tag. To apply an edited config, see
[Change settings without a push](#change-settings-without-a-push).

| Variable | Default | |
|---|---|---|
| `WEBHOOK_SECRET` | required | Secret that webhook calls must send |
| `REGISTRY_USERNAME`, `REGISTRY_PASSWORD` | none | Registry login; all services must then use the same registry |
| `CONFIG_PATH` | `config.yaml` (`/config.yaml` in the image, `/config/config.yaml` with Compose) | |
| `REDEPLOY_ALLOWED_IPS` | none: endpoint is off | IPs or CIDR ranges that may call `/-/redeploy/`, comma-separated |
| `TRUSTED_PROXIES` | none | IPs or CIDR ranges of reverse proxies whose `X-Forwarded-For` is believed |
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

## Change settings without a push

Edit the service in `config/config.yaml`, then call this from an allowed IP:

```sh
curl https://deploy.example.com/-/redeploy/service1
```

This recreates `service1` with the new settings and the image it already runs.
Nothing happens if it is running and its settings have not changed. Other edited services change on
their next push or redeploy call.

| Reply | |
|---|---|
| `202` | Queued; the result is in the log |
| `403` | Your IP is not in `REDEPLOY_ALLOWED_IPS`; the log shows which IP was seen |
| `404` | No such service in the config, or `REDEPLOY_ALLOWED_IPS` is not set |
| `500` | The config is invalid (the reply says why); the old one stays in use |

- A service that was never deployed, or whose `image` now names another
  repository, has to wait for a push.
- Without Compose, mount the directory that holds `config.yaml` and set
  `CONFIG_PATH`. With a single-file mount, edits may not reach the container.
- Changing the registry while a registry login is set needs a restart of
  deploy-service.

**Behind a reverse proxy**, deploy-service sees the proxy's IP instead of yours.
Put the proxy's IP in `TRUSTED_PROXIES` and make sure it sets `X-Forwarded-For`.
For a proxy running directly on the same host, that IP is the gateway of the
Docker network. Also publish the port as `127.0.0.1:8000:8000` in
`docker-compose.yml`, otherwise callers can go around the proxy and fake an
allowed IP.

**Upgrading:** `config.yaml` has moved to `config/config.yaml`. In a Git checkout
with your own edits in it:

```sh
cp config.yaml ../config.yaml.backup
git checkout config.yaml               # drops your edits, now in the backup
git pull
cp ../config.yaml.backup config/config.yaml
docker compose up -d --build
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
internal/config/    config.yaml parsing and reloading, matching pushes to services
internal/server/    HTTP server and the webhook and redeploy routes
internal/deploy/    deploy queue, container replacement, Docker client
```
