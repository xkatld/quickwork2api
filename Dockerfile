FROM node:22-alpine AS frontend-builder
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN rm -rf ./internal/admin/static
COPY --from=frontend-builder /web/dist ./internal/admin/static
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/quickproxy ./cmd/quickproxy

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata su-exec \
    && addgroup -S quickproxy \
    && adduser -S -G quickproxy -H -D quickproxy
WORKDIR /app
COPY --from=go-builder /out/quickproxy /usr/local/bin/quickproxy
COPY config.json /app/config.json
RUN sed -i 's/127\.0\.0\.1:8080/0.0.0.0:8080/g' /app/config.json \
    && mkdir -p /app/data \
    && chown -R quickproxy:quickproxy /app/data
EXPOSE 8080
VOLUME ["/app/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["sh", "-c", "mkdir -p /app/data && chown -R quickproxy:quickproxy /app/data && exec su-exec quickproxy /usr/local/bin/quickproxy \"$@\"", "--"]
CMD ["server", "-config", "/app/config.json"]
