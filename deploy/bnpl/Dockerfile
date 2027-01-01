# Use ArvanCloud's Docker Hub mirror.
FROM docker.arvancloud.ir/golang:1.27.4-alpine3.24 AS dependencies
WORKDIR /app

RUN apk add --no-cache git

# Optional Go module proxy override.
# ENV GOPROXY=https://goproxy.io,https://proxy.golang.org,direct

COPY go.mod go.sum ./

# Persist downloaded Go modules across builds.
RUN --mount=type=cache,id=bnpl-go-mod,target=/go/pkg/mod \
    go mod download -x

COPY cmd ./cmd
COPY pkg ./pkg
COPY internal ./internal
COPY gen ./gen

FROM dependencies AS runtime-builder
ARG BUILD_ENV=production

# Reuse the module cache and compiled Go packages.
RUN --mount=type=cache,id=bnpl-go-mod,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    case "$BUILD_ENV" in development|production) ;; *) exit 1;; esac && \
    CGO_ENABLED=0 go build -tags="go_json nomsgpack ${BUILD_ENV}" -trimpath \
    -ldflags='-s -w -extldflags "-static"' -o /out/bnpl ./cmd/bnpl

FROM dependencies AS dbadmin-builder
ARG BUILD_ENV=production

# Share the module and compilation caches with runtime-builder.
RUN --mount=type=cache,id=bnpl-go-mod,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    case "$BUILD_ENV" in development|production) ;; *) exit 1;; esac && \
    CGO_ENABLED=0 go build -tags="go_json nomsgpack ${BUILD_ENV}" -trimpath \
    -ldflags='-s -w -extldflags "-static"' -o /out/bnpl-dbadmin ./cmd/bnpl-dbadmin

# Build static grpcurl for development only.
FROM dependencies AS grpcurl-builder

# Reuse both Go caches when installing grpcurl.
RUN --mount=type=cache,id=bnpl-go-mod,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go install github.com/fullstorydev/grpcurl/cmd/grpcurl@v1.9.3

# Shared minimal runtime with Iran's timezone and a non-root user.
FROM docker.arvancloud.ir/alpine:3.24.4 AS base
RUN apk add --no-cache tzdata ca-certificates && \
    ln -snf /usr/share/zoneinfo/Asia/Tehran /etc/localtime && \
    echo "Asia/Tehran" > /etc/timezone && adduser -D bnpluser
WORKDIR /home/bnpluser/app
USER bnpluser

# Database administration image.
FROM base AS dbadmin
ENV CONFIG_FILE=configs/dbadmin.yaml
COPY --from=dbadmin-builder --chown=bnpluser:bnpluser /out/bnpl-dbadmin ./bnpl-dbadmin
COPY --chown=bnpluser:bnpluser configs/dbadmin.yaml ./configs/dbadmin.yaml
COPY --chown=bnpluser:bnpluser assets/db/migrations ./assets/db/migrations
ENTRYPOINT ["./bnpl-dbadmin"]
CMD ["--help"]

# Production runtime without outbound gRPC client keys.
FROM base AS runtime
ENV CONFIG_FILE=configs/runtime.yaml
COPY --from=runtime-builder --chown=bnpluser:bnpluser /out/bnpl ./bnpl
COPY --chown=bnpluser:bnpluser configs/runtime.yaml ./configs/runtime.yaml
COPY --chmod=755 --chown=bnpluser:bnpluser deploy/bnpl/entrypoint.sh ./entrypoint.sh
EXPOSE 7080 7080
CMD ["./entrypoint.sh"]

# Development runtime with debugging tools and gRPC mTLS materials.
FROM runtime AS runtime-development
USER root

# Network troubleshooting tools for Hamravesh development only.
RUN apk add --no-cache \
    bind-tools \
    busybox-extras \
    curl \
    iproute2 \
    iputils \
    mtr \
    netcat-openbsd \
    nmap \
    nmap-ncat \
    openssl \
    tcpdump \
    traceroute \
    vim \
    wget

COPY --from=grpcurl-builder --chmod=755 /go/bin/grpcurl /usr/local/bin/grpcurl

# Restrict access to the mTLS certificate directory.
RUN mkdir -p /home/bnpluser/app/certs \
    && chown bnpluser:bnpluser /home/bnpluser/app/certs \
    && chmod 700 /home/bnpluser/app/certs

COPY --chown=bnpluser:bnpluser --chmod=644 \
    deploy/bnpl/hamravesh/certs/ca.crt \
    /home/bnpluser/app/certs/ca.crt

COPY --chown=bnpluser:bnpluser --chmod=644 \
    deploy/bnpl/hamravesh/certs/bnpl-service.crt \
    /home/bnpluser/app/certs/bnpl-service.crt

# Private key: development image only.
COPY --chown=bnpluser:bnpluser --chmod=600 \
    deploy/bnpl/hamravesh/certs/bnpl-service.key \
    /home/bnpluser/app/certs/bnpl-service.key

USER bnpluser

# Obtain the official Grafana Alloy binary.
FROM docker.arvancloud.ir/grafana/alloy:v1.22.0 AS alloy-binary

# Development runtime with Alloy, supervisord, and logrotate.
FROM runtime-development AS runtime-development-alloy
USER root

# gcompat supports the glibc-linked Alloy binary on Alpine.
RUN apk add --no-cache \
        gcompat \
        logrotate \
        supervisor \
    && mkdir -p \
        /var/log/services/bnpl-service \
        /var/log/services/alloy-data \
        /var/log/services/logrotate \
        /etc/alloy \
        /home/bnpluser/app/logging \
    && chown -R bnpluser:bnpluser /var/log/services \
    && chown -R bnpluser:bnpluser /home/bnpluser/app/logging

COPY --from=alloy-binary --chmod=755 /bin/alloy /usr/local/bin/alloy

COPY --chown=bnpluser:bnpluser --chmod=644 \
    deploy/bnpl/hamravesh/logging/config.alloy \
    /etc/alloy/config.alloy

COPY --chown=bnpluser:bnpluser --chmod=644 \
    deploy/bnpl/hamravesh/logging/supervisord.conf \
    /etc/supervisord.conf

COPY --chown=bnpluser:bnpluser --chmod=644 \
    deploy/bnpl/hamravesh/logging/logrotate.conf \
    /home/bnpluser/app/logging/logrotate.conf

COPY --chown=root:root --chmod=755 \
    deploy/bnpl/hamravesh/logging/entrypoint-alloy.sh \
    /home/bnpluser/app/logging/entrypoint-alloy.sh

COPY --chown=bnpluser:bnpluser --chmod=755 \
    deploy/bnpl/hamravesh/logging/rotate-logs.sh \
    /home/bnpluser/app/logging/rotate-logs.sh

COPY --chown=bnpluser:bnpluser --chmod=755 \
    deploy/bnpl/hamravesh/logging/quit-on-bnpl-fatal.sh \
    /home/bnpluser/app/logging/quit-on-bnpl-fatal.sh

# Root initializes volume permissions; supervised processes run as bnpluser.
USER root

ENTRYPOINT ["/home/bnpluser/app/logging/entrypoint-alloy.sh"]

# Keep the original default target (without Alloy or supervisor).
FROM runtime-development
