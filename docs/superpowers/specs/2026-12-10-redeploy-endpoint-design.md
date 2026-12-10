# Redeploy endpoint: design

Status: approved 2026-12-10

## Intent
Change a managed service's environment variables in `config.yaml` and apply them
without a new image push. This is about services such as `service1`, not about
redeploying deploy-service itself.

## Approaches
- **A. `GET /-/redeploy/{service}`, restricted by IP (picked by the user).** Names
  the service, works remotely and reports config mistakes in the response. Needs
  IP rules.
- B. Reload on `SIGHUP` and redeploy whatever changed. Less code and no network
  access, but needs a shell on the host and reports only to the log.

Items marked *(call)* were proposed by the author and approved with the design.

## Request
1. Check the caller's IP.
2. Re-read and validate `config.yaml`. If it is invalid, keep the old config.
3. Queue a redeploy of the named service and reply. The result is in the log.

| Status | When |
|---|---|
| `202` | Redeploy queued |
| `403` | IP not allowed |
| `404` | Service not in the config, or the endpoint is disabled |
| `500` | Config is invalid; the body says why |

## Redeploy
- Uses the image of the service's current container, with the new settings. It
  never moves to a newer image. *(call)*
- Pull, replacement and rollback work as they do for a push.
- If nothing changed and the container is running, nothing happens.
- A service with no container yet fails with a log message: it needs a first push.
- If the config now names another registry or repository, it also fails and waits
  for a push, because the running image is no longer the configured one. *(call)*

## Config reload
- The new config also applies to later pushes; otherwise the next push would
  bring back the old variables.
- Only the named service is redeployed. Other edited services change on their
  next push or redeploy call. *(call)*
- Removing a service from the config does not stop its container.
- The rule that a registry login is only used with one registry is checked again
  on reload, so the login cannot be sent to a different registry.

## Queue
Pushes and redeploys of one service must not undo each other:
- The current image is looked up when the redeploy runs, not when it is requested.
- A redeploy never replaces the image of a waiting push, but that push is deployed
  with the new settings.

## IP restriction
Set in deploy-service's environment, not in `config.yaml` *(call)*:

| Variable | Default | |
|---|---|---|
| `REDEPLOY_ALLOWED_IPS` | none: endpoint disabled | Comma-separated IPs or CIDR ranges |
| `TRUSTED_PROXIES` | none | Proxies whose `X-Forwarded-For` is believed |

- Invalid values stop startup.
- `X-Forwarded-For` is ignored unless the connection comes from a trusted proxy.
  It is then read from right to left, and the first address that is not a trusted
  proxy is the caller. A malformed header is rejected.
- Behind a proxy on the same host, the proxy appears as the Docker network's
  gateway address. Port 8000 should then only be published on `127.0.0.1`, so
  that nobody can go around the proxy. The README will explain this.

## Compose change
Editors often save by replacing the file, which a single-file mount does not
follow. So:
- Move `config.yaml` to `config/config.yaml` and mount the `config` directory.
- Compose and `make run` set `CONFIG_PATH` to the new location. The image default
  stays `/config.yaml`, so other existing setups keep working.
- Existing Compose setups move the file once and run `docker compose up -d`.

## Non-goals
Redeploying deploy-service itself, choosing or rolling back to an image version,
deploying the newest image, redeploying all services at once, reporting the deploy
result in the response.

## Left to the builder
Package layout, names, log messages, and how the active config is shared between
requests. Tests cover the IP rules, reload, queue behaviour and image lookup.
