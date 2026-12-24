# Build stage: compile a static binary inside a container.
FROM golang:1.27-alpine AS build
WORKDIR /src

# Proxy build args (optional). Enable with:
#   docker build --build-arg HTTP_PROXY=http://host.docker.internal:8888 ...
ARG HTTP_PROXY
ARG HTTPS_PROXY
ENV http_proxy=${HTTP_PROXY} https_proxy=${HTTPS_PROXY}
# Go module proxy override (optional). On networks where the host proxy is
# unreachable from containers but direct outbound works, build with:
#   docker build --build-arg GOPROXY=https://proxy.golang.org,direct ...
ARG GOPROXY
ENV GOPROXY=${GOPROXY}

COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/opentunnel-server ./cmd/server

# Runtime stage: minimal image, non-root user, healthcheck via busybox wget.
FROM alpine:3.21
RUN addgroup -S app && adduser -S -G app app
COPY --from=build /out/opentunnel-server /usr/local/bin/opentunnel-server
USER app
WORKDIR /data
ENV HTTP_LISTEN=:8080 TLS_LISTEN=:8443 DATABASE_FILE=/data/opentunnel.db
EXPOSE 8080 8443
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/health || exit 1
ENTRYPOINT ["/usr/local/bin/opentunnel-server"]
