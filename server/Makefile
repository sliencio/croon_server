BINARY  := croon-server
VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test fmt vet run clean linux-amd64 linux-arm64 release docker

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/$(BINARY) ./cmd/reader

test:
	go test ./...

fmt:
	gofmt -w .

vet:
	go vet ./...

run:
	go run ./cmd/reader

clean:
	rm -rf bin

linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" \
		-o bin/$(BINARY)-linux-amd64 ./cmd/reader

linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" \
		-o bin/$(BINARY)-linux-arm64 ./cmd/reader

release: linux-amd64 linux-arm64
	@echo "built:" && ls -lh bin/

# 需要 docker buildx：docker buildx create --use
docker:
	docker buildx build --platform linux/amd64,linux/arm64 \
		-t croon/server:$(VERSION) --push .
