# syntax=docker/dockerfile:1

# Stage 1: Build React SPA
FROM --platform=$BUILDPLATFORM node:26-alpine AS web-builder
WORKDIR /src/web
RUN npm install -g pnpm@10
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm exec tsc --noEmit && pnpm run build

# Stage 2: Build static Go binary (embeds web/dist)
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go-builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
ARG APP_VERSION=dev
ARG APP_COMMIT=
ARG APP_BUILD_DATE=
RUN GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} CGO_ENABLED=0 \
    go build -trimpath \
    -ldflags="-s -w -X 'github.com/HomoLand/RedTeaBill/internal/buildinfo.Version=${APP_VERSION}' -X 'github.com/HomoLand/RedTeaBill/internal/buildinfo.Commit=${APP_COMMIT}' -X 'github.com/HomoLand/RedTeaBill/internal/buildinfo.BuildDate=${APP_BUILD_DATE}'" \
    -o /out/redteabill ./cmd/redteabill \
    && go version -m /out/redteabill | grep -q "GOARCH=${TARGETARCH:-amd64}"

# Stage 3: Prepare non-root writable directories for distroless
FROM --platform=$BUILDPLATFORM alpine:3.25 AS rootfs-prep
RUN mkdir -p /rootfs/data /rootfs/tmp && chown -R 65532:65532 /rootfs/data /rootfs/tmp && chmod 0700 /rootfs/data

# Stage 4: Minimal nonroot runtime (Kubernetes restricted PSS compliant)
FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.source="https://github.com/HomoLand/RedTeaBill"
LABEL org.opencontainers.image.licenses="LicenseRef-MITNC-1.0"
USER 65532:65532
COPY --from=go-builder /out/redteabill /redteabill
COPY --from=rootfs-prep --chown=65532:65532 /rootfs/data /data
COPY --from=rootfs-prep --chown=65532:65532 /rootfs/tmp /tmp

ENV LISTEN_ADDR=:8080 \
    DATA_DIR=/data \
    TMPDIR=/tmp \
    DB_DRIVER=sqlite \
    BASE_CURRENCY=CNY

EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/redteabill"]
