# The development container of Surfmonkey: Go at the version of go.mod, Debian's Chromium (so that
# the tests that drive a real browser run), shellcheck, and the other tools that the checks of CI
# need. devcontainer.json builds it, adds Node.js for the documentation and runs `make setup`.
# Nothing in here ships: the release images are the Dockerfiles in the root of the repository.
#
# GO_VARIANT follows go.mod, and a test (tools/devenv) fails when the two disagree.
ARG GO_VARIANT=1.26-trixie
FROM mcr.microsoft.com/devcontainers/go:${GO_VARIANT}

# --no-install-recommends keeps out the desktop that chromium would pull in; the two font packages
# are what pages ask for most, so that screenshots here look like the ones made elsewhere.
RUN apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        chromium fonts-liberation fonts-noto-color-emoji \
        make zip unzip shellcheck python3 python3-pip python3-venv \
    && rm -rf /var/lib/apt/lists/*

# Debian protects the system Python from pip. This container is for development and thrown away,
# so `pip install` (make mcp-test and make action-test need packages) may go ahead.
ENV PIP_BREAK_SYSTEM_PACKAGES=1
