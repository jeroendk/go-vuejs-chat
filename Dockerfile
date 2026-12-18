# syntax=docker/dockerfile:1

# Build the frontend.
FROM node:25-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Build the server. modernc.org/sqlite is pure Go, so no C compiler is needed.
FROM golang:1.27-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/chat ./cmd/chat \
 && mkdir /out/data

# A minimal image that runs as a non-root user.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=server /out/chat /chat
COPY --from=server --chown=nonroot:nonroot /out/data /data
COPY --from=web /web/dist /web
ENV STATIC_DIR=/web \
    DATABASE_PATH=/data/chat.db
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/chat"]
