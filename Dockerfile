# syntax=docker/dockerfile:1

# One Dockerfile, three images. Pick one with --target:
#
#   docker build --target server       -t grm-back/server .
#   docker build --target synchronizer -t grm-back/synchronizer .
#   docker build --target migrate      -t grm-back/migrate .
#
# The binaries are built together in one stage, so building all three images
# compiles the module once. The runtime images are distroless (no shell, no
# package manager) and run as an unprivileged user.

ARG GO_VERSION=1.26

FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src

# Dependencies first, so a source change does not re-download modules.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath \
      -ldflags "-s -w" \
      -o /out/ ./cmd/server ./cmd/synchronizer ./cmd/migrate

# Shared runtime base: CA certificates (GitLab, Keycloak, SMTP over TLS),
# tzdata, and the nonroot user (uid 65532).
FROM gcr.io/distroless/static-debian12:nonroot AS runtime
WORKDIR /app
USER nonroot:nonroot

FROM runtime AS migrate
COPY --from=build /out/migrate /app/migrate
ENTRYPOINT ["/app/migrate"]
CMD ["-db", "all", "up"]

FROM runtime AS synchronizer
COPY --from=build /out/synchronizer /app/synchronizer
ENTRYPOINT ["/app/synchronizer"]

FROM runtime AS server
COPY --from=build /out/server /app/server
ENV HTTP_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/app/server"]
