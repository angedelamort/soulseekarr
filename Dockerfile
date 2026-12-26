# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /src/web/dist/ ./web/assets/build/
RUN CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" GOAMD64=v1 GOARM64=v8.0 \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/soulseekd ./cmd/soulseekd

FROM alpine:3.24
ARG VERSION=dev
LABEL org.opencontainers.image.title="Soulseekarr" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="GPL-3.0"
ENV PUID=1000 \
    PGID=1000
RUN apk add --no-cache ca-certificates tzdata su-exec \
    && mkdir -p /config /downloads /shares \
    && chown 1000:1000 /config /downloads /shares
WORKDIR /config
COPY --from=builder /out/soulseekd /usr/local/bin/soulseekd
COPY deploy/synology/config.example.yaml /usr/local/share/soulseekarr/config.yaml
COPY LICENSE.md /usr/local/share/licenses/soulseekarr/LICENSE.md
COPY --chmod=755 deploy/entrypoint.sh /usr/local/bin/docker-entrypoint.sh
EXPOSE 8842/tcp 50300/tcp
HEALTHCHECK --interval=30s --timeout=3s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8842/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["--config", "/config/config.yaml"]
