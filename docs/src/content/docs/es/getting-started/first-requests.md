---
title: Primeras peticiones
description: "Un recorrido guiado por las principales formas de petición: capturas de una sola vez, emulación, extracción, sesiones, scripts de automatización y trabajos."
sidebar:
  order: 4
keywords: [tutorial, ejemplos, curl, sesiones, automatización, trabajos]
sourceDigest: 8460780729c5
---

Esta página da por hecho que hay un servidor en `localhost:9876` sin claves de API. Si usas claves, añade `-H 'X-API-Key: <clave>'` a cada llamada. Las respuestas están abreviadas.

## Peticiones de una sola vez

Todo endpoint de `/api/v1/` que recibe una `url` es una operación *de una sola vez*: Surfmonkey abre un contexto de navegador aislado, carga la página, realiza la operación y descarta el contexto. El cuerpo de la petición empieza siempre con los mismos campos de navegación (`url` o `html`, `waitUntil`, `timeout`, `headers`, `cookies`, …) y los mismos campos de emulación (`device`, `viewport`, `locale`, …), seguidos de los campos propios del endpoint.

```sh
curl -s -X POST localhost:9876/api/v1/text \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","waitUntil":"networkidle"}' | jq .
```

```json
{
  "content": "Example Domain\nThis domain is for use in illustrative examples in documents. …",
  "length": 192,
  "meta": {
    "navigation": { "url": "https://example.com/", "status": 200, "protocol": "h2", "durationMs": 412, "redirects": [] },
    "durationMs": 530
  }
}
```

Toda respuesta JSON de una operación de una sola vez lleva un objeto `meta` con el resultado de la navegación, los resultados de las `actions` y el tiempo total de procesamiento. Los endpoints que devuelven un único documento lo colocan en `data` (`/metadata`, `/links`, `/seo`, …); los demás usan un campo con nombre (`content`, `items`, `cookies`, `har`, …).

### Emulación en cualquier petición

Los campos de emulación son comunes a todos los endpoints de una sola vez y a las sesiones:

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com",
  "device": "Pixel 7",
  "locale": "ja-JP",
  "timezone": "Asia/Tokyo",
  "geolocation": {"latitude": 35.6762, "longitude": 139.6503},
  "colorScheme": "dark",
  "reducedMotion": "reduce",
  "networkPreset": "slow-3g",
  "cpuThrottlingRate": 4,
  "extraHeaders": {"X-Debug": "1"},
  "blockResourceTypes": ["Font", "Media"],
  "injectStyles": [".ad, .cookie-banner { display: none !important }"],
  "fullPage": true
}' -o tokyo.png
```

### Renderizar HTML en lugar de una URL

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d '{
  "html": "<!doctype html><h1>Invoice #42</h1><img src=\"/logo.png\"><p>Thanks!</p>",
  "baseUrl": "https://assets.example.com/",
  "format": "A4",
  "margin": "15mm"
}' -o invoice.pdf
```

`baseUrl` hace que las URL relativas del HTML se resuelvan contra un origen real, de modo que las hojas de estilo y las imágenes se cargan.

### Peticiones de documento a medida

La propia petición del documento puede usar cualquier método, cuerpo y cabeceras: el navegador hace la petición, así que el resultado es una página renderizada y no una respuesta en bruto:

```sh
curl -s -X POST localhost:9876/api/v1/fetch -H 'Content-Type: application/json' -d '{
  "url": "https://httpbin.org/post",
  "method": "POST",
  "headers": {"Content-Type": "application/json", "Authorization": "Bearer t0k3n"},
  "body": "{\"hello\":\"world\"}",
  "cookies": [{"name": "session", "value": "abc", "domain": "httpbin.org"}],
  "includeBody": true,
  "includeNetwork": true
}' | jq '.navigation.status, .body[:200]'
```

### Extracción estructurada

```sh
curl -s -X POST localhost:9876/api/v1/extract -H 'Content-Type: application/json' -d '{
  "url": "https://news.ycombinator.com",
  "root": ".athing",
  "fields": [
    {"name": "rank", "selector": ".rank", "regex": "(\\d+)"},
    {"name": "title", "selector": ".titleline a"},
    {"name": "url", "selector": ".titleline a", "attribute": "href"},
    {"name": "site", "selector": ".sitestr", "default": "news.ycombinator.com"}
  ],
  "limit": 5
}' | jq '.items[0]'
```

```json
{ "rank": "1", "title": "…", "url": "https://…", "site": "…" }
```

### Todo a la vez

`/render` combina varias extracciones en una sola carga de página:

```sh
curl -s -X POST localhost:9876/api/v1/render -H 'Content-Type: application/json' -d '{
  "url": "https://example.com",
  "include": ["screenshot", "metadata", "text", "links", "seo", "performance"],
  "screenshot": {"fullPage": true, "format": "webp"}
}' | jq 'keys'
```

## Acciones antes de la captura

Cualquier petición de una sola vez acepta `actions`, una lista de pasos que se ejecutan después de cargar la página y antes de la operación. Úsala para cerrar avisos, iniciar sesión, desplazarte o esperar contenido:

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/dashboard",
  "actions": [
    {"type": "click", "selector": "#accept-cookies", "optional": true},
    {"type": "fill", "selector": "#email", "value": "demo@example.com"},
    {"type": "fill", "selector": "#password", "value": "secret"},
    {"type": "click", "selector": "button[type=submit]", "waitForNavigation": true},
    {"type": "wait", "selector": ".chart", "state": "visible"},
    {"type": "scrollToBottom"}
  ],
  "fullPage": true
}' -o dashboard.png
```

La [guía de automatización](/es/guides/automation/) enumera los 74 tipos de paso; `POST /api/v1/automate` ejecuta un script y devuelve el resultado de cada paso.

## Sesiones

Cuando una sola petición no basta (flujos de varias páginas, inspeccionar el estado entre pasos, recibir eventos en streaming), crea una sesión. Una sesión es un contexto de navegador aislado con sus propias cookies, almacenamiento y caché, y contiene páginas.

```sh
# crea una sesión, abre una página y navega en una sola llamada
SESSION=$(curl -s -X POST localhost:9876/api/v1/sessions -H 'Content-Type: application/json' \
  -d '{"name":"checkout","ttl":600000,"url":"https://shop.example.com","emulation":{"device":"iPad Pro 11"}}')
SID=$(echo "$SESSION" | jq -r .session.id)
PID=$(echo "$SESSION" | jq -r .page.id)
P="localhost:9876/api/v1/sessions/$SID/pages/$PID"

curl -s -X POST $P/click  -H 'Content-Type: application/json' -d '{"selector":".add-to-cart"}'
curl -s -X POST $P/wait   -H 'Content-Type: application/json' -d '{"selector":".cart-count","text":"1"}'
curl -s $P/cookies | jq '.cookies | length'
curl -s "$P/network/requests?type=XHR" | jq '.requests[].url'
curl -s "$P/console" | jq '.entries[] | select(.level=="error")'
curl -o cart.png "$P/screenshot?fullPage=true"

# recibe en streaming todo lo que hace la página
curl -N "$P/events?types=request,response,console,navigation"

# terminado
curl -X DELETE localhost:9876/api/v1/sessions/$SID
```

Las sesiones caducan tras un TTL de inactividad (`sessions.defaultTtl`, 10 minutos de forma predeterminada); cualquier petición que toque la sesión reinicia el reloj, y `POST …/touch` lo hace de forma explícita. La [guía de sesiones](/es/guides/sessions/) cubre las páginas, el historial, los cambios de emulación, la interceptación y el acceso directo a DevTools.

## Lotes y trabajos

Ejecuta varias operaciones de una sola vez en una única petición:

```sh
curl -s -X POST localhost:9876/api/v1/batch -H 'Content-Type: application/json' -d '{
  "concurrency": 3,
  "operations": [
    {"id": "home", "type": "screenshot", "request": {"url": "https://example.com", "encoding": "base64"}},
    {"id": "meta", "type": "metadata",   "request": {"url": "https://example.com"}},
    {"id": "pdf",  "type": "pdf",        "request": {"url": "https://example.com", "encoding": "base64"}}
  ]
}' | jq '.succeeded, .failed, [.results[] | {id, ok, status}]'
```

O envía un trabajo y vuelve más tarde (o recibe un webhook):

```sh
JOB=$(curl -s -X POST localhost:9876/api/v1/jobs -H 'Content-Type: application/json' -d '{
  "type": "pdf",
  "request": {"url": "https://example.com", "format": "A4"},
  "callbackUrl": "https://hooks.example.com/surfmonkey",
  "metadata": {"invoice": "42"}
}')
JID=$(echo "$JOB" | jq -r .id)
curl -s localhost:9876/api/v1/jobs/$JID | jq .status        # en cola → en ejecución → completado
curl -o out.pdf localhost:9876/api/v1/jobs/$JID/result       # 409 (conflicto) hasta que el trabajo se haya completado
```

## Errores

Los errores son documentos `application/problem+json` con un `code` estable:

```sh
curl -s -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"http://169.254.169.254/latest/meta-data/"}' | jq .
```

```json
{
  "type": "https://surfmonkey.newfoundcodes.com/errors/url_denied",
  "title": "Forbidden",
  "status": 403,
  "detail": "host 169.254.169.254 resolves to a link-local address",
  "instance": "/api/v1/screenshot",
  "code": "url_denied",
  "requestId": "4d1c…"
}
```

Compara por `code`, no por `detail`. La [página de errores](/es/api/errors/) explica cada código y cuándo tiene sentido reintentar.
