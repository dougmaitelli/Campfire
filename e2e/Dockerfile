ARG PLAYWRIGHT_VERSION
FROM golang:1.27-bookworm AS go
FROM node:26-bookworm-slim AS node
FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble AS local
COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local/bin/node /usr/local/bin/node
ENV PATH="/usr/local/go/bin:${PATH}"
RUN apt-get update \
    && apt-get install -y --no-install-recommends build-essential \
    && rm -rf /var/lib/apt/lists/* \
    && npm install --global pnpm@11.28.5
WORKDIR /work/e2e
ENV CI=true CAMPFIRE_E2E_RENDERER=docker

# CI exports only the server. Shards run in the stock Playwright image and
# don't need Go, build-essential or a second copy of the browser toolchain.
FROM go AS harness
WORKDIR /work
COPY backend/go.mod backend/go.sum backend/
RUN go -C backend mod download
COPY backend/ backend/
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY e2e/scripts/start.mjs e2e/scripts/
RUN node e2e/scripts/start.mjs --build-server

FROM scratch AS server
COPY --from=harness /work/.cache/e2e/server /server
