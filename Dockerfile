# syntax=docker/dockerfile:1

# ---- 1. Frontend ---------------------------------------------------------
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
COPY web/scripts/ ./scripts/
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---- 2. Go binary (pure Go, no cgo) -------------------------------------
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w \
        -X github.com/Soup9x/Riskwatch/internal/version.Version=${VERSION} \
        -X github.com/Soup9x/Riskwatch/internal/version.Commit=${COMMIT} \
        -X github.com/Soup9x/Riskwatch/internal/version.Date=${BUILD_DATE}" \
      -o /out/riskwatch ./cmd/riskwatch \
 && mkdir -p /out/data

# ---- 3. Runtime: distroless static, non-root ----------------------------
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/riskwatch /usr/local/bin/riskwatch
COPY --from=build --chown=65532:65532 /out/data /data
ENV RISKWATCH_DATA_DIR=/data \
    RISKWATCH_PORT=9191
VOLUME ["/data"]
EXPOSE 9191
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/usr/local/bin/riskwatch", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/riskwatch"]
CMD ["serve"]
