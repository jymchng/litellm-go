# syntax=docker/dockerfile:1
# Multi-stage build for litellm-go
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w -X main.version=$(git describe --tags 2>/dev/null || echo docker)" -o /out/server ./cmd/server

FROM alpine:3.20
RUN adduser -D -u 10001 litellm && apk add --no-cache ca-certificates curl
COPY --from=build /out/server /usr/local/bin/server
COPY configs/ /etc/litellm/
USER litellm
EXPOSE 4000
HEALTHCHECK --interval=30s --timeout=3s --retries=3 \
  CMD curl -sf http://localhost:4000/health/liveliness || exit 1
ENTRYPOINT ["server"]
CMD ["--config", "/etc/litellm/config.prod.yaml"]
