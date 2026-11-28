---
title: Introducción
description: Qué es Surfmonkey, qué problemas resuelve y cómo encajan sus piezas.
sidebar:
  order: 1
keywords: [introducción, resumen, navegador headless, chromium, api rest]
sourceDigest: 02d171b14924
---

Surfmonkey es un servidor escrito en Go que lanza y supervisa Chromium headless y expone todo lo que el navegador puede hacer como una API HTTP. Ejecutas un solo binario (o un solo contenedor) —el navegador va incrustado y no hay que instalar nada más— y le hablas con peticiones JSON sencillas desde cualquier lenguaje.

## Qué hace

| Quieres… | Llama a |
| --- | --- |
| Convertir una URL o una cadena de HTML en un PNG, JPEG, WebP, PDF, archivo MHTML o grabación de vídeo | `POST /api/v1/screenshot`, `/pdf`, `/mhtml`, `/record` |
| Leer una página renderizada: HTML, texto, metadatos, enlaces, imágenes, tablas, formularios, encabezados, fuentes, JSON-LD, señales de SEO | `POST /api/v1/content`, `/text`, `/metadata`, `/links`, … |
| Extraer estructuras repetidas a registros JSON con selectores CSS o XPath | `POST /api/v1/extract` |
| Ejecutar JavaScript dentro de la página y recibir el resultado | `POST /api/v1/evaluate` |
| Pedir una URL *a través del navegador* con un método, un cuerpo, cabeceras y cookies a medida | `POST /api/v1/fetch` |
| Parecer un teléfono, una tableta, una tele, un rastreador, o un usuario en Tokio con una conexión 3G lenta y el modo oscuro activado | los campos `device`, `viewport`, `locale`, `timezone`, `networkPreset`, `colorScheme`… de cualquier petición |
| Mantener un navegador abierto, iniciar sesión, hacer clic, inspeccionar cookies, almacenamiento, consola y red, y recibir eventos en streaming | `POST /api/v1/sessions` y los endpoints de página |
| Bloquear, simular, retrasar o reescribir las peticiones que hace la página | reglas de interceptación |
| Describir un flujo de varios pasos como datos en lugar de como código | `POST /api/v1/automate` y el lenguaje de pasos |
| Ejecutar muchas operaciones en una sola petición, o en segundo plano con un webhook | `POST /api/v1/batch`, `POST /api/v1/jobs` |
| Comparar dos renderizados píxel a píxel | `POST /api/v1/compare` |

La lista completa son 266 operaciones en 22 grupos; consulta el [resumen de la API](/es/api/overview/).

## Por qué un servidor y no una biblioteca

Las bibliotecas de automatización de navegadores como Puppeteer y Playwright son excelentes cuando el código que necesita un navegador está escrito en JavaScript o Python y se ejecuta en una máquina que puede alojar Chromium. Surfmonkey es para los demás casos:

- **Pilas políglotas.** Un programa en Go, Rust, PHP, Elixir, Java o shell obtiene las mismas capacidades que un servicio de Node, sin enlaces (bindings) que mantener.
- **Infraestructura compartida.** Un único grupo de navegadores atiende a muchos llamantes con autenticación, limitación de tasa, control de concurrencia y métricas, en lugar de que cada servicio incluya su propio Chromium.
- **Fronteras operativas.** Chromium es un proceso grande, que consume mucha memoria y que de vez en cuando se cuelga. Ejecutarlo detrás de un servicio supervisado, con comprobaciones de salud, recursos acotados y reinicios automáticos, lo mantiene fuera del espacio de procesos de tu aplicación.
- **Uso declarativo.** La mayoría de las tareas de renderizado y de extracción caben en un solo documento JSON. El modelo de peticiones de Surfmonkey (navegar, emular, esperar, actuar, capturar) las cubre sin escribir código.
- **Sin navegador que gestionar.** Los binarios de las versiones incorporan una compilación fijada de Chrome for Testing que se descomprime en el primer arranque y se verifica con una suma de comprobación. No hay versión que hacer coincidir, ni paquete que instalar en el equipo, ni descarga en tiempo de ejecución; consulta [Navegador integrado](/es/concepts/embedded-browser/).

¿Ya usas otro servicio para esto, como Browserless, Gotenberg, urlbox, ScreenshotOne o un servidor de Playwright? [Migración](/es/migrating/) pone sus peticiones junto a las de Surfmonkey y dice qué no se traslada.

## Cómo está construido

```mermaid
flowchart LR
    C[HTTP clients] -->|JSON| API[HTTP layer<br/>auth · limits · validation]
    API --> E[Browser engine]
    subgraph E[Browser engine]
        direction TB
        P[Chromium pool] --> S1[Session = browser context]
        S1 --> P1[Page]
        S1 --> P2[Page]
    end
    P1 <-->|DevTools Protocol| CH[(Chromium)]
    API --> J[Job queue]
    J --> E
```

- La **capa HTTP** (`internal/api`) enlaza el JSON de forma estricta, comprueba las claves de API, aplica los límites de tasa, adquiere un *hueco de navegador* y convierte los errores de Go en documentos de problema RFC 9457. También genera el documento OpenAPI a partir de los tipos de Go al arrancar.
- El **motor de navegador** (`internal/browser`) lanza uno o varios procesos de Chromium, los vigila y modela las *sesiones* (contextos de navegador aislados) y las *páginas* (pestañas). Una página posee un escuchador de eventos ordenado, búferes acotados para la actividad de la consola y de la red, reglas de interceptación y una pequeña biblioteca auxiliar de JavaScript incorporada.
- Los **paquetes de apoyo** implementan la política de URL que evita la falsificación de peticiones del lado del servidor (SSRF), la limitación de tasa con cubo de fichas (token bucket), las métricas de Prometheus, la comparación de píxeles, los catálogos de dispositivos, la carga de la configuración y la cola de trabajos asíncronos.

La sección [Conceptos](/es/concepts/architecture/) recorre cada capa desde el socket TCP hasta el protocolo de DevTools, y de vuelta desde un evento de Chromium hasta un Server-Sent Event en el cliente.

## Adónde ir ahora

- [Inicio rápido](/es/getting-started/quick-start/): instala, ejecuta y haz la primera petición en dos minutos.
- [Instalación](/es/getting-started/installation/): paquetes para cada plataforma, Docker, compilación desde el código fuente y qué navegador se ejecuta.
- [Guías](/es/guides/screenshots/): una guía por capacidad, con cuerpos de petición completos.
- [Configuración](/es/configuration/overview/): todas las opciones y cómo se combinan y validan los ajustes.
- [Despliegue](/es/deployment/overview/): systemd, Docker, Kubernetes y Helm, Windows, macOS, proxies inversos y refuerzo de la seguridad.
- [Referencia de la API](/es/api/overview/): generada a partir del documento OpenAPI, con una página por grupo.
