.PHONY: build run test vet tidy docker clean

BIN := bin/culld

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o $(BIN) ./cmd/culld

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

clean:
	rm -rf bin
