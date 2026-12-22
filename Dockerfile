# syntax=docker/dockerfile:1
# Multi-stage build for litellm-go
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=docker
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w -X main.version=${VERSION}" -o /out/litellm-go ./cmd/litellm-go

FROM alpine:3.23
RUN adduser -D -u 10001 litellm && apk add --no-cache ca-certificates curl
COPY --from=build /out/litellm-go /usr/local/bin/litellm-go
COPY configs/ /etc/litellm/
USER litellm
EXPOSE 4000
HEALTHCHECK --interval=30s --timeout=3s --retries=3 \
  CMD curl -sf http://localhost:4000/health/liveliness || exit 1
ENTRYPOINT ["litellm-go"]
CMD ["--config", "/etc/litellm/config.prod.yaml"]
