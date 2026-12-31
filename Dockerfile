# Image "s3gram": nginx and the application binary under s6-overlay. Build context = the repository root.
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
ENV GOTOOLCHAIN=local \
    CGO_ENABLED=0
WORKDIR /src
# Dependencies first (cached layer).
COPY backend/go.mod backend/go.sum ./
RUN go mod download && go mod verify
COPY backend/ ./
ARG TARGETOS
ARG TARGETARCH
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/s3gram ./cmd/s3gram

FROM nginx:1.27-alpine
ARG S6_OVERLAY_VERSION=3.2.3.2
ARG TARGETARCH
RUN set -eu; \
    case "$TARGETARCH" in \
        amd64) arch=x86_64 ;; \
        arm64) arch=aarch64 ;; \
        *) echo "unsupported architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    apk add --no-cache xz; \
    cd /tmp; \
    for name in noarch "$arch"; do \
        file="s6-overlay-$name.tar.xz"; \
        url="https://github.com/just-containers/s6-overlay/releases/download/v$S6_OVERLAY_VERSION/$file"; \
        wget -q "$url" "$url.sha256"; \
        sha256sum -c "$file.sha256"; \
        tar -C / -Jxpf "$file"; \
        rm "$file" "$file.sha256"; \
    done
RUN addgroup -g 65532 s3gram \
    && adduser -D -H -u 65532 -G s3gram s3gram \
    && mkdir /data \
    && chown s3gram:s3gram /data
COPY --from=build /out/s3gram /app/s3gram
COPY gateway/default.conf.template /etc/nginx/templates/default.conf.template
COPY gateway/snippets /etc/nginx/snippets
COPY docker/rootfs/ /
RUN chmod +x /etc/s6-overlay/s6-rc.d/*/run /etc/s6-overlay/s6-rc.d/*/finish
# S6_KEEP_ENV passes the container environment to the services. CORS is off unless origins are named.
ENV S6_KEEP_ENV=1 \
    S6_BEHAVIOUR_IF_STAGE2_FAILS=2 \
    NGINX_ENVSUBST_FILTER="^GATEWAY_" \
    GATEWAY_PROXY_TIMEOUT="3600s" \
    GATEWAY_CORS_ALLOWED_ORIGINS_REGEX="" \
    GATEWAY_S3_CORS_ALLOWED_ORIGINS_REGEX="" \
    GATEWAY_CORS_ALLOWED_METHODS="GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS" \
    GATEWAY_CORS_ALLOWED_HEADERS="*, Authorization" \
    GATEWAY_CORS_EXPOSE_HEADERS="Content-Length, Content-Range, Accept-Ranges, ETag" \
    GATEWAY_CORS_MAX_AGE="600"
LABEL org.opencontainers.image.source="https://github.com/anvilm/s3gram" \
      org.opencontainers.image.licenses="MIT"
HEALTHCHECK --interval=5s --timeout=3s --retries=20 \
    CMD /app/s3gram healthcheck && wget -qO- http://127.0.0.1:8080/healthz >/dev/null
EXPOSE 8080 8090
VOLUME /data
# The base image stops with SIGQUIT; the init of s6-overlay shuts the services down on SIGTERM.
STOPSIGNAL SIGTERM
ENTRYPOINT ["/init"]
CMD []
