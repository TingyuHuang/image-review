.PHONY: build build-all run test vet tidy docker docker-multiarch clean

BIN := bin/culld
LDFLAGS := -s -w

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/culld

# Cross-compile static binaries for the architectures Synology NAS units use:
# x86_64 (Intel), ARM64 (e.g. DS220+/DS923+ ARM models), ARMv7 (older ARM units).
# CGO is disabled so these are fully static and need no target toolchain.
build-all:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64        go build -trimpath -ldflags "$(LDFLAGS)" -o bin/culld-linux-amd64 ./cmd/culld
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64        go build -trimpath -ldflags "$(LDFLAGS)" -o bin/culld-linux-arm64 ./cmd/culld
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7  go build -trimpath -ldflags "$(LDFLAGS)" -o bin/culld-linux-armv7 ./cmd/culld

run: build
	./$(BIN) -config deploy/config.example.yaml

test:
	go test ./...

vet:
	go vet ./...

tidy:
	go mod tidy

docker:
	docker build -f deploy/Dockerfile -t cull:latest .

# Multi-arch image for Synology Container Manager (amd64 + arm64 NAS models).
docker-multiarch:
	docker buildx build --platform linux/amd64,linux/arm64 -f deploy/Dockerfile -t cull:latest .

clean:
	rm -rf bin
