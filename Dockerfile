# Multi-stage static Go build -> <15MB scratch image with root CA bundle
FROM golang:1.24-alpine AS builder
WORKDIR /src

RUN apk add --no-cache ca-certificates git

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=0.1.0
ARG COMMIT=docker
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X github.com/xixihhhh/muxgate/internal/version.Version=${VERSION} -X github.com/xixihhhh/muxgate/internal/version.Commit=${COMMIT} -X github.com/xixihhhh/muxgate/internal/version.BuildDate=${BUILD_DATE}" \
    -o /out/muxgate ./cmd/muxgate

FROM scratch
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /out/muxgate /muxgate

ENV MUXGATE_ADDR=0.0.0.0:8787 \
    MUXGATE_DATA_DIR=/data \
    MUXGATE_MODE=dry-run

VOLUME ["/data"]
EXPOSE 8787

ENTRYPOINT ["/muxgate"]
CMD ["serve"]
