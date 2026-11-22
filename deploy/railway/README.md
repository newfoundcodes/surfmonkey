# Surfmonkey on Railway

Railway runs the project's container image; this directory adds what Railway cannot learn from the image: a health check on `/readyz` and the port. There are two ways to use it, and a recipe for publishing a template.

## From the image, with no files

The shortest way, and the one that needs nothing from this repository: create a project, add a service from a Docker image, and give it these.

| | |
| --- | --- |
| Image | `ghcr.io/newfoundcodes/surfmonkey:1.0.0` (the release you run) |
| Variable `SURFMONKEY_SECURITY_API_KEYS` | a key you generate, for example `openssl rand -hex 24` |
| Variable `PORT` | `9876` |
| Settings → Deploy → Healthcheck path | `/readyz` |
| Variable `SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS` | the number of browser slots, such as `4`; about 1.5 GiB of memory each |
| Variables `SURFMONKEY_BROWSER_ARGS`, `SURFMONKEY_LIMITS_GUARDS_MIN_FREE_SHM_BYTES` | `--disable-dev-shm-usage`, `0` when the platform's `/dev/shm` is small |

Railway routes public traffic to the port in the `PORT` variable and checks a deployment's health there, so set it even though the image listens on 9876 by itself. Then generate a public domain for the service.

## From this directory

Point a service at a repository (this one, or your fork) and set its root directory to `deploy/railway`. [`railway.json`](railway.json) is Railway's config as code: it builds the [`Dockerfile`](Dockerfile), checks `/readyz` for up to two minutes, and restarts the service when it fails, up to five times. The Dockerfile only pins the image tag (the `IMAGE_TAG` build argument, which a service variable of that name changes) and names the port. You still set the key:

```sh
railway variables --set "SURFMONKEY_SECURITY_API_KEYS=$(openssl rand -hex 24)"
```

## Publishing a template

Railway keeps templates in its own service, not in a repository, so there is no file to commit; create it in the dashboard (workspace settings, Templates):

1. Add a service from the Docker image above.
2. Add the variables from the table. For the key, use a template variable function so that each deployment gets its own: `${{secret(40, "abcdefghijklmnopqrstuvwxyz0123456789")}}`. For the public URL, which the OpenAPI document and job callbacks use, set `SURFMONKEY_SERVER_PUBLIC_URL` to `https://${{RAILWAY_PUBLIC_DOMAIN}}`.
3. Set the healthcheck path to `/readyz` in the service's deploy settings, because a service from an image does not read `railway.json`.
4. Publish it, and share the template's link.

The dashboard's wording changes; Railway's [templates documentation](https://docs.railway.com/templates) is the reference.

## Things to know

- **The service is public** once it has a domain, and the API key is its only protection.
- **Sessions and jobs belong to the instance that created them.** A redeploy or a restart ends them, and a second replica would split them: read [scaling](https://newfoundcodes.github.io/surfmonkey/deployment/scaling/) first.
- **The sandbox depends on the platform.** The image keeps its sandbox fallback on, so the server starts whether or not the platform lets Chromium create its sandbox. `GET /api/v1/system/info` shows `browser.sandbox` and `browser.sandboxFallback`: check which one you got.
- CI checks `railway.json` against Railway's schema; it does not deploy anything.
