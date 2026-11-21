---
title: Reverse proxy
description: Putting nginx, Caddy, Traefik or HAProxy in front of Surfmonkey — TLS, timeouts for long renders, Server-Sent Events, body sizes, forwarded addresses and authentication at the edge.
sidebar:
  order: 7
keywords: [reverse proxy, nginx, caddy, traefik, haproxy, tls, sse, timeouts]
---

A proxy in front of Surfmonkey handles TLS, hostnames, edge authentication and rate limiting with the tools you already run. Four things need attention: **timeouts** (renders take seconds to minutes), **SSE** (no buffering), **body size** (inline HTML and uploads) and **client addresses** (`X-Forwarded-For` with `server.trustedProxies`).

Surfmonkey side:

```yaml
server:
  host: 127.0.0.1
  port: 9876
  publicUrl: https://render.example.com
  trustedProxies: ["127.0.0.1", "::1"]
```

## nginx

```nginx
upstream surfmonkey { server 127.0.0.1:9876; keepalive 32; }

server {
    listen 443 ssl http2;
    server_name render.example.com;
    ssl_certificate     /etc/letsencrypt/live/render.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/render.example.com/privkey.pem;

    client_max_body_size 40m;            # ≥ server.maxBodyBytes

    location / {
        proxy_pass http://surfmonkey;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 330s;         # > limits.maxOperationTimeout + security.queueTimeout
        proxy_send_timeout 330s;
        proxy_request_buffering off;     # stream large bodies
    }

    # Server-Sent Events: never buffer, keep the connection open
    location ~ ^/api/v1/sessions/[^/]+/pages/[^/]+/events$ {
        proxy_pass http://surfmonkey;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 1h;
        chunked_transfer_encoding on;
    }

    # optional: keep metrics private
    location /metrics { allow 10.0.0.0/8; deny all; proxy_pass http://surfmonkey; }
}
```

Surfmonkey already sends `X-Accel-Buffering: no` on SSE responses, which nginx honours even without the dedicated location block; the block mainly extends the read timeout.

## Caddy

```txt title="Caddyfile"
render.example.com {
    reverse_proxy 127.0.0.1:9876 {
        flush_interval -1                       # stream SSE and large bodies
        transport http {
            read_timeout 330s
            write_timeout 330s
            dial_timeout 5s
        }
    }
    request_body { max_size 40MB }
}
```

Caddy manages certificates automatically and passes `X-Forwarded-For` by default.

## Traefik

```yaml title="dynamic.yaml"
http:
  routers:
    surfmonkey:
      rule: Host(`render.example.com`)
      entryPoints: [websecure]
      service: surfmonkey
      tls: { certResolver: letsencrypt }
      middlewares: [surfmonkey-limits]
  middlewares:
    surfmonkey-limits:
      buffering: { maxRequestBodyBytes: 41943040 }
  services:
    surfmonkey:
      loadBalancer:
        servers: [{ url: "http://127.0.0.1:9876" }]
        responseForwarding: { flushInterval: 100ms }
```

```yaml title="traefik.yaml (static)"
entryPoints:
  websecure:
    address: ":443"
    transport:
      respondingTimeouts: { readTimeout: 330s, writeTimeout: 330s, idleTimeout: 180s }
serversTransport:
  forwardingTimeouts: { responseHeaderTimeout: 330s }
```

## HAProxy

```txt title="haproxy.cfg"
frontend https
    bind :443 ssl crt /etc/haproxy/certs/render.example.com.pem
    option forwardfor
    timeout client 330s
    default_backend surfmonkey

backend surfmonkey
    timeout server 330s
    timeout tunnel 1h            # SSE
    option http-no-delay
    http-request set-header X-Forwarded-Proto https
    server sm1 127.0.0.1:9876 check inter 10s
```

## Several backends

With more than one Surfmonkey behind the proxy, session traffic has to reach the node that holds the session. Turn on `server.affinity.cookie: surfmonkey_node` on the nodes and let the proxy stick on it:

```nginx
upstream surfmonkey {
    server 10.0.0.11:9876;   # render-1 (server.nodeName)
    server 10.0.0.12:9876;   # render-2
    sticky route $cookie_surfmonkey_node;   # nginx Plus; open source: map $cookie_surfmonkey_node to an upstream
    keepalive 32;
}
```

```txt title="haproxy.cfg"
backend surfmonkey
    cookie surfmonkey_node preserve        # the nodes set it; HAProxy only reads it
    server render-1 10.0.0.11:9876 check cookie render-1
    server render-2 10.0.0.12:9876 check cookie render-2
```

```yaml title="traefik (dynamic configuration)"
http:
  services:
    surfmonkey:
      loadBalancer:
        sticky: { cookie: { name: surfmonkey_node } }
        healthCheck: { path: /readyz, interval: 5s }
        servers: [{ url: http://10.0.0.11:9876 }, { url: http://10.0.0.12:9876 }]
```

Clients that do not keep cookies, or proxies without cookie stickiness, can route on the session id in the path instead, or you can place [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy) between the edge proxy and the nodes: it routes sessions and jobs by id without any configuration on the edge. Use `/readyz` as the health check in every case — a node that is draining or short on resources takes itself out of rotation through it. See [Scaling](/deployment/scaling/#horizontal-several-nodes).

## Authentication at the edge

Keep Surfmonkey's own keys and let the proxy add them, so credentials of your users never equal the server's key:

```nginx
location / {
    auth_request /oauth2/auth;                       # or basic auth, mTLS, JWT validation …
    proxy_set_header X-API-Key "sk_live_…";          # injected after the proxy authenticated the caller
    proxy_pass http://surfmonkey;
}
```

Per-user rate limits (`limit_req` in nginx, `rate_limit` in Caddy) complement Surfmonkey's per-key limiter.

## Health checks and metrics

Point load balancer health checks at `/readyz` (browser healthy) rather than `/health`? Both return 503 when no browser is healthy; `/readyz` is the conventional name. Scrape `/metrics` directly from the backend or through an allow-listed location; it is unauthenticated by default (`metrics.requireAuth` to change that).

## Checklist

- Read/send timeouts above `limits.maxOperationTimeout` (5 min default) plus `security.queueTimeout`.
- Buffering off and long timeouts for `…/events`.
- Body limit at or above `server.maxBodyBytes`.
- `X-Forwarded-For` forwarded and `server.trustedProxies` set to the proxy addresses.
- `server.publicUrl` set so the OpenAPI document and job `Location` headers advertise the external URL.
- HTTP/1.1 keep-alive between proxy and backend (`proxy_http_version 1.1`, `keepalive`).
- With several backends: cookie stickiness on `server.affinity.cookie`, path hashing on the session id, or `surfmonkey proxy` in between; `/readyz` as the health check so draining nodes leave the rotation.
