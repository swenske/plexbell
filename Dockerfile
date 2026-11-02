# syntax=docker/dockerfile:1
ARG GO_IMAGE=golang:1.27-trixie
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian13:nonroot

# Cross-compiled on the build platform for the target architecture: no emulation for arm64.
# hadolint ignore=DL3006
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/plexbell ./cmd/plexbell \
 && mkdir -p /out/data /out/config

# hadolint ignore=DL3006
FROM ${RUNTIME_IMAGE}
ARG VERSION=dev
ARG BUILD_RELEASE=dev
LABEL org.opencontainers.image.title="plexbell" \
      org.opencontainers.image.description="Notifications (ntfy) for new movies, episodes and albums on Plex Media Servers" \
      org.opencontainers.image.url="https://gitlab.sw-servers.net/swenske/plexbell" \
      org.opencontainers.image.source="https://gitlab.sw-servers.net/swenske/plexbell" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}" \
      io.plexbell.build="${BUILD_RELEASE}"
COPY --from=build /out/plexbell /usr/local/bin/plexbell
# a named volume mounted on /data starts with this ownership (the image runs as nonroot, 65532)
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build /out/config /config
ENV PLEXBELL_CONFIG=/config/config.yaml \
    PLEXBELL_STATE_FILE=/data/state.json
VOLUME ["/data"]
HEALTHCHECK --interval=60s --timeout=10s --start-period=2m --retries=3 CMD ["plexbell", "healthcheck"]
ENTRYPOINT ["plexbell"]
CMD ["run"]
