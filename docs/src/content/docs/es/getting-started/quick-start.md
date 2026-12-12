---
title: Inicio rápido
description: Instala Surfmonkey, arranca el servidor y haz tu primera captura de pantalla en unos dos minutos.
sidebar:
  order: 2
keywords: [inicio rápido, instalar, primera petición, captura de pantalla, tutorial]
sourceDigest: 41f8f5e7da7d
---

No hay nada que instalar aparte del propio Surfmonkey: cada binario de las versiones, cada instalador y la imagen de Docker contienen su propia compilación de Chromium ([cómo funciona](/es/concepts/embedded-browser/)). En Linux el navegador necesita las bibliotecas compartidas de Chromium, que los paquetes y la imagen traen consigo.

## 1. Instalar

Elige la opción que prefieras; todas te dan el mismo binario `surfmonkey`.

```sh title="Debian / Ubuntu"
curl -LO https://github.com/newfoundcodes/surfmonkey/releases/latest/download/surfmonkey_1.0.0-1_amd64.deb
sudo apt install ./surfmonkey_1.0.0-1_amd64.deb
```

```sh title="macOS"
curl -LO https://github.com/newfoundcodes/surfmonkey/releases/latest/download/Surfmonkey-1.0.0-macos-universal.pkg
sudo installer -pkg Surfmonkey-1.0.0-macos-universal.pkg -target /
```

```powershell title="Windows (PowerShell con privilegios elevados)"
Invoke-WebRequest https://github.com/newfoundcodes/surfmonkey/releases/latest/download/Surfmonkey-1.0.0-windows-amd64.msi -OutFile surfmonkey.msi
msiexec /i surfmonkey.msi /qn
```

```sh title="Docker"
docker run -d --name surfmonkey -p 9876:9876 --shm-size=1g ghcr.io/newfoundcodes/surfmonkey:latest
```

```sh title="Binario suelto (cualquier plataforma)"
curl -LO https://github.com/newfoundcodes/surfmonkey/releases/latest/download/surfmonkey-1.0.0-linux-amd64.tar.gz
tar xzf surfmonkey-1.0.0-linux-amd64.tar.gz && sudo mv surfmonkey /usr/local/bin/
```

Sustituye `1.0.0` por la versión que aparece en la [página de versiones](https://github.com/newfoundcodes/surfmonkey/releases). Los paquetes de Linux y de Windows instalan un servicio del sistema que queda habilitado pero **no iniciado** hasta que lo inicies tú (el paquete de macOS arranca su daemon de launchd de inmediato); los comandos de abajo ejecutan el servidor en primer plano para que veas lo que ocurre.

:::tip[¿Compilas desde el código fuente?]
`make build` descarga el navegador fijado y lo incrusta. Un simple `go install github.com/newfoundcodes/surfmonkey/cmd/surfmonkey@latest` te da un binario *ligero* (slim) que usa en su lugar un Chromium, Chrome, Brave o Edge ya instalado; consulta [Instalación](/es/getting-started/installation/#from-source).
:::

## 2. Comprobar el entorno

```sh
surfmonkey doctor
```

```text
surfmonkey 1.0.0 (abc1234) built 2026-11-18T10:00:00Z with go1.26.0 for linux/amd64
[ OK ] config         defaults (no file found)
[ OK ] validate       configuration is valid
[ OK ] embedded       chrome-headless-shell 158.0.8127.36 (linux64), unpacks into /home/you/.cache/surfmonkey/browser
[ OK ] browser        /home/you/.cache/surfmonkey/browser/chrome-headless-shell-158.0.8127.36-linux-amd64/chrome-headless-shell (bundled)
[ OK ] launch         HeadlessChrome/158.0.8127.36 (protocol 1.3, V8 15.8.62.31)
[ OK ] render         rendered a test document
[ OK ] screenshot     1280x800 png, 8514 bytes
```

`doctor` verifica el navegador integrado, lo descomprime la primera vez (en menos de un segundo), lo lanza, renderiza una página y termina. Cuando falta algo —normalmente una biblioteca compartida en un Linux mínimo— imprime la lista exacta de paquetes que hay que instalar. Ejecutarlo como root (por ejemplo dentro de un contenedor sencillo) no es ningún problema: Chromium no puede usar su sandbox como root, así que Surfmonkey lo arranca sin sandbox y lo indica con una línea `[WARN] sandbox`.

## 3. Arrancar el servidor

```sh
surfmonkey serve
```

```text
INFO browser pool started executable=…/chrome-headless-shell source=bundled instances=1 version=HeadlessChrome/158.0.8127.36 sandbox=true
INFO surfmonkey listening url=http://127.0.0.1:9876 version=1.0.0 operations=268 auth=false
```

De forma predeterminada el servidor escucha en `127.0.0.1:9876` sin autenticación. Ambos son valores de configuración: `--server.host 0.0.0.0 --server.port 8080` o las variables de entorno equivalentes los cambian. No expongas nunca el servidor más allá del loopback sin definir `security.apiKeys`; consulta [Autenticación](/es/api/authentication/).

## 4. Hacer peticiones

```sh
# estado de salud
curl -s localhost:9876/health | jq .status
# "ok"

# captura de pantalla de la página completa mediante GET (ideal para <img src>)
curl -o example.png 'localhost:9876/api/v1/screenshot?url=https://example.com&fullPage=true'

# PDF con un cuerpo JSON
curl -X POST localhost:9876/api/v1/pdf \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","format":"A4","printBackground":true}' \
  -o example.pdf

# metadatos, Open Graph y JSON-LD
curl -s -X POST localhost:9876/api/v1/metadata \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com"}' | jq .

# emula un teléfono en modo oscuro con el idioma alemán
curl -X POST localhost:9876/api/v1/screenshot \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","device":"iPhone 14 Pro","colorScheme":"dark","locale":"de-DE"}' \
  -o phone.png
```

Todo endpoint binario puede devolver JSON en su lugar: añade `"encoding":"json"` para obtener un [`CaptureEnvelope`](/es/api/endpoints/capture/#schema-captureenvelope) con los datos en base64, las dimensiones y el resultado de la navegación (URL final, estado, cabeceras, redirecciones y tiempos).

## 5. Explorar la API

- `http://localhost:9876/docs`: referencia interactiva que sirve el propio servidor.
- `http://localhost:9876/openapi.json`: el documento OpenAPI 3.1, listo para generadores de código.
- `GET /api/v1/routes`, `/api/v1/capabilities`, `/api/v1/limits`: lo que ofrece esta instancia y los límites que aplica.
- [Primeras peticiones](/es/getting-started/first-requests/) continúa el recorrido con sesiones, scripts de automatización y trabajos.

## Ejecutarlo como servicio

Los paquetes registran un servicio que puedes habilitar cuando hayas escrito un archivo de configuración:

```sh title="Linux"
sudo editor /etc/surfmonkey/config.yaml
sudo systemctl enable --now surfmonkey
```

```sh title="macOS"
sudo editor /usr/local/etc/surfmonkey/config.yaml
sudo launchctl bootstrap system /Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist
```

```powershell title="Windows"
notepad C:\ProgramData\Surfmonkey\config.yaml
sc start Surfmonkey
```

Consulta [Despliegue](/es/deployment/overview/) para ver los detalles de cada plataforma.
