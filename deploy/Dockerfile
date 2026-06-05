# Stage 1: build the CGO-free Go binary (web UI is embedded via go:embed).
FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/culld ./cmd/culld

# Stage 2: runtime image with the external media tools.
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
        ffmpeg \
        libimage-exiftool-perl \
        libraw-bin \
        ca-certificates \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/culld /usr/local/bin/culld

# Volumes: photo library, thumbnail cache + db.
VOLUME ["/photos", "/var/cache/cull"]
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/culld"]
CMD ["-config", "/etc/cull/config.yaml"]
