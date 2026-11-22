# syntax=docker/dockerfile:1
# Build context: repository root.  docker build -f deploy/Dockerfile -t wasched:dev .

FROM node:22-alpine AS frontend
RUN corepack enable && corepack prepare pnpm@11.16.0 --activate
WORKDIR /src/frontend
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY frontend/ ./
RUN pnpm build

FROM golang:1.27-alpine AS backend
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
    CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /wasched ./cmd/wasched

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=backend /wasched /wasched
USER nonroot
EXPOSE 8080 9090
ENTRYPOINT ["/wasched"]
CMD ["serve"]
