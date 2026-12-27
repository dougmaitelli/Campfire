# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS theme-assets
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
COPY backend/internal/campfire/themes/ internal/campfire/themes/
RUN go run ./internal/campfire/themes/generate > /themes.json

FROM node:26-alpine AS web-source
WORKDIR /src/web
RUN npm install --global pnpm@11.28.5
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY --from=theme-assets /themes.json /themes.json
ENV CAMPFIRE_THEME_ASSETS=/themes.json
COPY web/ ./

FROM web-source AS frontend
RUN pnpm run build

FROM web-source AS demo-frontend
RUN VITE_CAMPFIRE_MOCK=true pnpm run build

FROM golang:1.27-alpine AS go-source
RUN apk add --no-cache build-base bash
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./

FROM go-source AS demo-build
RUN go build -buildvcs=false -trimpath -ldflags="-s -w" -o /out/campfire-mock ./cmd/campfire-mock

FROM go-source AS build
COPY --from=frontend /src/web/dist ./internal/campfire/webui/dist
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
ARG REQUIRE_CHANGELOG=false
COPY scripts/build-spark-bundles.sh scripts/build-ldflags.sh /src/scripts/
COPY deploy/systemd/spark.service /src/deploy/systemd/spark.service
RUN bash /src/scripts/build-spark-bundles.sh
ENV CGO_ENABLED=1
RUN release_flags="-s -w -linkmode external -extldflags '-static' $(sh /src/scripts/build-ldflags.sh)" \
    && go build -tags production -buildvcs=false -trimpath -ldflags "$release_flags" -o /out/campfire ./cmd/campfire \
    && go build -buildvcs=false -trimpath -ldflags "$release_flags" -o /out/spark ./cmd/spark \
    && go test -tags production -ldflags "$release_flags" ./internal/campfire/webui ./internal/campfire/sparkbundle \
    && if [ "$REQUIRE_CHANGELOG" = true ]; then \
         CAMPFIRE_TEST_BINARY=/out/campfire go test -ldflags "$release_flags" \
           -count=1 -run '^TestBundledPanelChangelog$' ./internal/campfire/service; \
       fi

# Export statically linked Linux binaries without a dependency on host glibc.
FROM scratch AS binaries
COPY --from=build /out/ /

FROM alpine:3.25 AS base
RUN apk add --no-cache ca-certificates \
    && addgroup -g 10001 campfire \
    && adduser -D -H -u 10001 -G campfire campfire \
    && mkdir -p /var/lib/campfire \
    && chown 10001:10001 /var/lib/campfire
USER 10001:10001
WORKDIR /var/lib/campfire
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1

# Keep the mock backend on loopback, just as in development. Only the
# same-origin frontend and its proxy listen on the container network.
FROM base AS demo
ENV XDG_DATA_HOME=/var/lib/campfire
COPY --from=caddy:2-alpine /usr/bin/caddy /usr/bin/caddy
COPY deploy/demo/Caddyfile /etc/caddy/Caddyfile
COPY --from=demo-frontend /src/web/dist /srv
COPY --from=demo-build /out/campfire-mock /usr/local/bin/campfire-mock
EXPOSE 8080
ENTRYPOINT ["sh", "-c", "caddy start --config /etc/caddy/Caddyfile && exec campfire-mock demo"]

FROM base AS runtime
COPY --from=build /out/campfire /usr/local/bin/campfire
ENV CAMPFIRE_DATABASE=/var/lib/campfire/panel.db \
    CAMPFIRE_DATA=/var/lib/campfire \
    CAMPFIRE_LISTEN=0.0.0.0:8080
VOLUME ["/var/lib/campfire"]
EXPOSE 8080 8443
ENTRYPOINT ["/usr/local/bin/campfire"]
