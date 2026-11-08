# syntax=docker/dockerfile:1.7

ARG GO_VERSION=1.26

# --- build stage -------------------------------------------------------------
FROM golang:${GO_VERSION}-bookworm AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=0.0.0-dev
ARG COMMIT=unknown
ARG DATE=unknown
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath \
      -ldflags "-s -w -X github.com/newfoundcodes/surfmonkey/internal/version.Version=${VERSION} -X github.com/newfoundcodes/surfmonkey/internal/version.Commit=${COMMIT} -X github.com/newfoundcodes/surfmonkey/internal/version.Date=${DATE} -X github.com/newfoundcodes/surfmonkey/internal/version.BuiltBy=docker" \
      -o /out/surfmonkey ./cmd/surfmonkey

# --- runtime stage -----------------------------------------------------------
FROM debian:bookworm-slim AS runtime
LABEL org.opencontainers.image.title="Surfmonkey" \
      org.opencontainers.image.description="Headless Chromium as an HTTP API" \
      org.opencontainers.image.source="https://github.com/newfoundcodes/surfmonkey" \
      org.opencontainers.image.licenses="MIT"

ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      chromium \
      ca-certificates \
      fonts-liberation fonts-noto-core fonts-noto-color-emoji fonts-noto-cjk fonts-dejavu-core \
      tini tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 surfmonkey \
    && useradd --system --uid 10001 --gid surfmonkey --home /var/lib/surfmonkey --create-home --shell /usr/sbin/nologin surfmonkey \
    && mkdir -p /etc/surfmonkey /var/lib/surfmonkey/downloads \
    && chown -R surfmonkey:surfmonkey /var/lib/surfmonkey

COPY --from=build /out/surfmonkey /usr/local/bin/surfmonkey
COPY packaging/docker/config.yaml /etc/surfmonkey/config.yaml

ENV SURFMONKEY_CONFIG=/etc/surfmonkey/config.yaml \
    SURFMONKEY_SERVER_HOST=0.0.0.0 \
    SURFMONKEY_BROWSER_PATH=/usr/bin/chromium \
    SURFMONKEY_BROWSER_DOWNLOAD_DIR=/var/lib/surfmonkey/downloads

USER surfmonkey
WORKDIR /var/lib/surfmonkey
EXPOSE 9876
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/usr/local/bin/surfmonkey", "health"]
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/surfmonkey"]
CMD ["serve"]
