# syntax=docker/dockerfile:1.7

ARG GO_VERSION=1.26

# --- build stage -------------------------------------------------------------
# Runs on the build platform and cross-compiles for TARGETOS/TARGETARCH, so a
# multi-arch build never compiles Go under emulation. The Chromium build pinned
# in internal/bundled/browsers.lock.json is downloaded, verified and embedded
# into the binary (-tags bundled).
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=0.0.0-dev
ARG COMMIT=unknown
ARG DATE=unknown
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/root/.cache/surfmonkey-bundle \
    go run ./tools/bundle fetch --os "${TARGETOS}" --arch "${TARGETARCH}" \
 && GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" go build -trimpath -tags bundled \
      -ldflags "-s -w -X github.com/newfoundcodes/surfmonkey/internal/version.Version=${VERSION} -X github.com/newfoundcodes/surfmonkey/internal/version.Commit=${COMMIT} -X github.com/newfoundcodes/surfmonkey/internal/version.Date=${DATE} -X github.com/newfoundcodes/surfmonkey/internal/version.BuiltBy=docker" \
      -o /out/surfmonkey ./cmd/surfmonkey

# --- runtime stage -----------------------------------------------------------
# No browser package is installed: the binary carries its own Chromium build.
# Only Chromium's shared libraries and fonts come from the distribution.
FROM debian:bookworm-slim AS runtime
LABEL org.opencontainers.image.title="Surfmonkey" \
      org.opencontainers.image.description="Headless Chromium as an HTTP API, browser included" \
      org.opencontainers.image.source="https://github.com/newfoundcodes/surfmonkey" \
      org.opencontainers.image.licenses="AGPL-3.0-only"

ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates tini tzdata fontconfig \
      libasound2 libatk-bridge2.0-0 libatk1.0-0 libatspi2.0-0 libdbus-1-3 libexpat1 libgbm1 \
      libglib2.0-0 libnspr4 libnss3 libudev1 libx11-6 libxcb1 libxcomposite1 libxdamage1 \
      libxext6 libxfixes3 libxkbcommon0 libxrandr2 \
      fonts-liberation fonts-noto-core fonts-noto-color-emoji fonts-noto-cjk fonts-dejavu-core \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 surfmonkey \
    && useradd --system --uid 10001 --gid surfmonkey --home /var/lib/surfmonkey --create-home --shell /usr/sbin/nologin surfmonkey \
    && mkdir -p /etc/surfmonkey /var/lib/surfmonkey/downloads /opt/surfmonkey \
    && chown -R surfmonkey:surfmonkey /var/lib/surfmonkey

COPY --from=build /out/surfmonkey /usr/local/bin/surfmonkey
COPY packaging/docker/config.yaml /etc/surfmonkey/config.yaml

# Unpack the embedded browser into the image layer so containers start
# instantly and can run with a read-only root filesystem. The font cache is
# built system-wide and the browser is started once as the runtime user, so
# the first request does not pay Chromium's first-run costs (measured at
# 10+ seconds on a fresh host with the CJK and emoji fonts above). Chromium
# traps under the CPU emulation that builds the image of another
# architecture, so only an image of the builder's own is warmed.
ARG BUILDARCH
ARG TARGETARCH
RUN /usr/local/bin/surfmonkey browser install --browser.bundle-dir /opt/surfmonkey/browser \
 && chmod -R a+rX /opt/surfmonkey \
 && /usr/local/bin/surfmonkey browser verify --browser.bundle-dir /opt/surfmonkey/browser \
 && fc-cache -f >/dev/null 2>&1 \
 && if [ "$TARGETARCH" = "$BUILDARCH" ]; then \
      runuser -u surfmonkey -- /usr/local/bin/surfmonkey browser install --warm --browser.bundle-dir /opt/surfmonkey/browser --browser.no-sandbox=true; \
    fi

# /var/lib/surfmonkey holds the state that outlives a container: the job
# database, session snapshots and downloads. Mount a volume there to keep
# queued jobs across restarts.
ENV SURFMONKEY_CONFIG=/etc/surfmonkey/config.yaml \
    SURFMONKEY_SERVER_HOST=0.0.0.0 \
    SURFMONKEY_DATA_DIR=/var/lib/surfmonkey \
    SURFMONKEY_BROWSER_DOWNLOAD_DIR=/var/lib/surfmonkey/downloads
VOLUME ["/var/lib/surfmonkey"]

USER surfmonkey
WORKDIR /var/lib/surfmonkey
EXPOSE 9876
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/usr/local/bin/surfmonkey", "health"]
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/surfmonkey"]
CMD ["serve"]
