# syntax=docker/dockerfile:1
# Build context: repository root.  docker build -f deploy/Dockerfile -t 223:dev .

FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/pnpm-lock.yaml ./
# pnpm version comes from the "packageManager" field in package.json.
RUN corepack enable && corepack install
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY frontend/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS backend
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend/ ./
# Replace the committed placeholder with the real SPA before embedding.
RUN rm -rf internal/web/dist
COPY --from=frontend /src/frontend/dist internal/web/dist
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /223 ./cmd/223

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=backend /223 /223
LABEL org.opencontainers.image.source="https://github.com/dusansimic/223"
USER nonroot
EXPOSE 8080 9090
HEALTHCHECK --interval=15s --timeout=3s --retries=3 CMD ["/223","healthcheck"]
ENTRYPOINT ["/223"]
CMD ["serve"]
