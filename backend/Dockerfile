# Stage 1: Build React + Vite SPA
FROM node:22-alpine AS web-builder
WORKDIR /web
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# Stage 2: Build Go backend binaries
FROM golang:1.25-alpine AS go-builder
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-w -s" -o /out/server ./cmd/server
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-w -s" -o /out/migrate ./cmd/migrate

# Stage 3: Minimal runtime image
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget && \
    adduser -D -u 10001 appuser
WORKDIR /app
COPY --from=go-builder /out/server /app/server
COPY --from=go-builder /out/migrate /app/migrate
COPY --from=web-builder /web/dist /app/web
COPY backend/migrations /app/migrations
RUN mkdir -p /app/uploads && chown -R appuser:appuser /app
USER appuser
EXPOSE 8080
ENTRYPOINT ["/bin/sh", "-c", "/app/migrate && exec /app/server"]
