# Surfmonkey on Fly.io

[`fly.toml`](fly.toml) runs the project's container image as a Fly.io app: HTTPS terminated by Fly, a health check on `/readyz`, and one Machine that is never stopped.

## Use it

```sh
cd deploy/fly
fly launch --no-deploy --copy-config --name my-surfmonkey --region ams
fly secrets set SURFMONKEY_SECURITY_API_KEYS="$(openssl rand -hex 24)"
fly deploy
```

`fly launch` writes your app name into `fly.toml`. Pin the image tag in `[build]` to the release you run and change it when you move to another. The app answers at `https://my-surfmonkey.fly.dev`, with the key as `Authorization: Bearer <key>` or `X-API-Key`:

```sh
curl -fsS https://my-surfmonkey.fly.dev/readyz
curl -fsS -H "X-API-Key: $KEY" https://my-surfmonkey.fly.dev/api/v1/system/info
```

## What it sets

| Setting | Value | Why |
| --- | --- | --- |
| `kill_signal`, `kill_timeout` | `SIGTERM`, `30` | Surfmonkey drains on SIGTERM and needs time to stop its browsers; Fly's default signal is SIGINT. The server waits up to 20 seconds for requests by default |
| `auto_stop_machines` | `off`, with `min_machines_running = 1` | Sessions and jobs belong to the Machine that created them, and a stopped Machine loses them |
| `[http_service.concurrency]` | requests, soft 4, hard 8 | The soft limit is the number of browser slots, so Fly sends the next request to another Machine before the first one queues |
| `[[http_service.checks]]` | `GET /readyz` | Needs a healthy browser: a Machine that cannot render gets no traffic |
| `SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS` | `4` | One request per browser slot; keep it equal to the soft limit |
| `SURFMONKEY_BROWSER_ARGS`, `SURFMONKEY_LIMITS_GUARDS_MIN_FREE_SHM_BYTES` | `--disable-dev-shm-usage`, `0` | The platform decides the size of `/dev/shm`; Chromium keeps its buffers in `/tmp` with this flag, so the guard that watches `/dev/shm` has nothing to do |
| `[[vm]]` | `shared-cpu-2x`, 4 GB | Chromium wants memory more than anything: about 1.5 GiB per slot. Shared CPUs are throttled under sustained load: use `cpu_kind = "performance"` for steady traffic |

## Things to know

- **The app is public.** Fly serves it on the internet as soon as it is deployed, so the API key is the only protection unless you restrict access some other way. Set the key before the first deploy, as above.
- **Several Machines split the sessions.** `fly scale count 2` adds a Machine; a session lives in one of them, and Fly's proxy does not pin a client to the Machine that holds its session. Read [scaling](https://newfoundcodes.github.io/surfmonkey/deployment/scaling/) first.
- **The sandbox depends on the platform.** The image keeps its sandbox fallback on, so the server starts whether or not the Machine lets Chromium create its sandbox. `GET /api/v1/system/info` shows `browser.sandbox` and `browser.sandboxFallback`: check which one you got.
- CI parses `fly.toml` and checks its settings against the server's configuration; it does not deploy it.
