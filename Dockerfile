# Build natively and cross-compile. The digest pins the multi-platform index.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd/ ./cmd/
COPY internal/ ./internal/
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=0.7.0
ARG COMMIT=docker
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build \
    -mod=readonly -trimpath \
    -ldflags="-s -w -X github.com/xixihhhh/muxgate/internal/version.Version=${VERSION} -X github.com/xixihhhh/muxgate/internal/version.Commit=${COMMIT} -X github.com/xixihhhh/muxgate/internal/version.BuildDate=${BUILD_DATE}" \
    -o /out/muxgate ./cmd/muxgate && mkdir -p /out/root/data /out/root/tmp

FROM scratch
ARG VERSION=0.7.0
ARG COMMIT=docker
ARG BUILD_DATE=unknown
LABEL org.opencontainers.image.title="MuxGate" \
      org.opencontainers.image.source="https://github.com/xixihhhh/muxgate" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}" \
      org.opencontainers.image.licenses="MIT" \
      io.modelcontextprotocol.server.name="io.github.xixihhhh/muxgate"
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /out/muxgate /muxgate
COPY --from=builder --chown=65532:65532 /out/root/ /

ENV MUXGATE_ADDR=0.0.0.0:8787 \
    MUXGATE_DATA_DIR=/data \
    MUXGATE_MODE=dry-run
USER 65532:65532
VOLUME ["/data"]
EXPOSE 8787
ENTRYPOINT ["/muxgate"]
CMD ["serve"]
