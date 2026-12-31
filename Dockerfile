FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.25@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build

WORKDIR /src
COPY go.mod go.sum ./
COPY third_party ./third_party
RUN go mod download && go mod verify

COPY cmd/traefik-manager ./cmd/traefik-manager
COPY internal ./internal
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -mod=readonly -trimpath -ldflags="-s -w" -o /traefik-manager ./cmd/traefik-manager

FROM --platform=$BUILDPLATFORM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS assets

RUN apk add --no-cache curl tar libstdc++

WORKDIR /app
COPY scripts/fetch-asset.sh scripts/vendor-assets.sha256 ./scripts/
RUN mkdir -p static/vendor/monaco static/vendor/monaco-themes static/vendor/scalar static/vendor/phosphor \
             static/vendor/fonts/inter static/vendor/fonts/jetbrains-mono

ARG BUILDARCH
RUN if [ "$BUILDARCH" = arm64 ]; then \
      scripts/fetch-asset.sh "https://github.com/tailwindlabs/tailwindcss/releases/download/v4.3.5/tailwindcss-linux-arm64-musl" /usr/local/bin/tailwindcss; \
    else \
      scripts/fetch-asset.sh "https://github.com/tailwindlabs/tailwindcss/releases/download/v4.3.5/tailwindcss-linux-x64-musl" /usr/local/bin/tailwindcss; \
    fi \
    && chmod +x /usr/local/bin/tailwindcss

RUN scripts/fetch-asset.sh --tar-xz "https://registry.npmjs.org/@phosphor-icons/web/-/web-2.1.2.tgz" /tmp \
    && for w in regular bold fill thin light duotone; do \
         cat /tmp/package/src/$w/style.css; \
       done \
       | sed 's|url("./|url("./phosphor/|g' \
       > static/vendor/phosphor.css \
    && cp /tmp/package/src/*/Phosphor*.woff2 /tmp/package/LICENSE static/vendor/phosphor/ \
    && rm -rf /tmp/package

RUN scripts/fetch-asset.sh "https://cdnjs.cloudflare.com/ajax/libs/qrcodejs/1.0.0/qrcode.min.js" static/vendor/qrcode.min.js

RUN scripts/fetch-asset.sh --tar-xz "https://registry.npmjs.org/@dagrejs/dagre/-/dagre-3.1.5.tgz" /tmp \
    && cp /tmp/package/dist/dagre.min.js static/vendor/ \
    && cp /tmp/package/LICENSE static/vendor/dagre-LICENSE \
    && rm -rf /tmp/package

RUN scripts/fetch-asset.sh --tar-xz "https://registry.npmjs.org/monaco-editor/-/monaco-editor-0.58.0.tgz" /tmp \
    && mv /tmp/package/min/vs /tmp/package/LICENSE /tmp/package/ThirdPartyNotices.txt static/vendor/monaco/ \
    && rm -rf /tmp/package

RUN scripts/fetch-asset.sh --tar-xz "https://registry.npmjs.org/@scalar/api-reference/-/api-reference-1.89.0.tgz" /tmp \
    && cp /tmp/package/dist/browser/standalone.js /tmp/package/LICENSE /tmp/package/THIRD_PARTY_NOTICES static/vendor/scalar/ \
    && rm -rf /tmp/package

RUN scripts/fetch-asset.sh --tar-xz "https://registry.npmjs.org/monaco-themes/-/monaco-themes-0.4.8.tgz" /tmp \
    && cp "/tmp/package/themes/GitHub Light.json" "/tmp/package/themes/GitHub Dark.json" /tmp/package/LICENSE static/vendor/monaco-themes/ \
    && rm -rf /tmp/package

RUN scripts/fetch-asset.sh --tar-xz "https://registry.npmjs.org/@fontsource/inter/-/inter-6.0.2.tgz" /tmp \
    && sed "s|url(\([\"']\{0,1\}\)./files/|url(\1./inter/|g" /tmp/package/index.css > static/vendor/fonts/inter.css \
    && cp /tmp/package/files/*.woff2 /tmp/package/LICENSE static/vendor/fonts/inter/ \
    && rm -rf /tmp/package

RUN scripts/fetch-asset.sh --tar-xz "https://registry.npmjs.org/@fontsource/jetbrains-mono/-/jetbrains-mono-6.0.2.tgz" /tmp \
    && sed "s|url(\([\"']\{0,1\}\)./files/|url(\1./jetbrains-mono/|g" /tmp/package/index.css > static/vendor/fonts/jetbrains-mono.css \
    && cp /tmp/package/files/*.woff2 /tmp/package/LICENSE static/vendor/fonts/jetbrains-mono/ \
    && rm -rf /tmp/package

RUN scripts/fetch-asset.sh --tar-xz "https://registry.npmjs.org/country-flag-emoji-polyfill/-/country-flag-emoji-polyfill-0.1.10.tgz" /tmp \
    && cp /tmp/package/dist/TwemojiCountryFlags.woff2 static/vendor/fonts/ \
    && cp /tmp/package/LICENSE.md static/vendor/fonts/TwemojiCountryFlags-LICENSE.md \
    && rm -rf /tmp/package

COPY static ./static
COPY locale ./locale
COPY scripts/image/docker_api.txt ./core/docker_api.py
COPY internal/pages/templates ./internal/pages/templates
RUN tailwindcss -i static/css/tailwind.input.css -o static/css/tailwind.css --minify \
    && chmod -R a+rX,go-w static locale core

FROM scratch AS stylesheet
COPY --from=assets /app/static/css/tailwind.css /

FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

LABEL org.opencontainers.image.title="Traefik Manager" \
      org.opencontainers.image.description="Web UI to manage Traefik routes, middlewares, and services" \
      org.opencontainers.image.url="https://github.com/chr0nzz/traefik-manager" \
      org.opencontainers.image.source="https://github.com/chr0nzz/traefik-manager" \
      org.opencontainers.image.licenses="GPL-3.0"

RUN apk upgrade --no-cache && apk add --no-cache git ca-certificates curl tzdata su-exec \
    && rm -f /etc/group- /etc/passwd- /etc/shadow- \
    && mkdir -p /app/config /app/backups \
    && for name in flask gunicorn python python3; do ln -s traefik-manager "/usr/local/bin/$name"; done

WORKDIR /app

COPY --from=assets /app/static ./static
COPY --from=assets /app/locale ./locale
COPY --from=assets /app/core ./core
COPY --chmod=755 scripts/docker-entrypoint.sh ./scripts/docker-entrypoint.sh
COPY --from=build /traefik-manager /usr/local/bin/traefik-manager

ENV CERT_RESOLVER=cloudflare
ENV DOMAINS=example.com
ENV TRAEFIK_API_URL=http://traefik:8080
ENV LANG=C.UTF-8
ENV HOME=/tmp

EXPOSE 5000

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD ["traefik-manager", "healthcheck"]

ENTRYPOINT ["/app/scripts/docker-entrypoint.sh"]
CMD ["traefik-manager"]
