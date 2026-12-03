BINARY := .dist/dotctl
GOFLAGS := -trimpath

.PHONY: build test test-race cross lint fmt vet clean resources

resources:
	go generate ./cmd/dotctl

build: resources
	CGO_ENABLED=0 go build $(GOFLAGS) -o $(BINARY) ./cmd/dotctl

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal pkg

lint: vet
	go run github.com/golangci/golangci-lint/cmd/golangci-lint@latest run

cross:
	CGO_ENABLED=0 GOOS=linux  GOARCH=amd64 go build $(GOFLAGS) -o .dist/dotctl-linux-amd64 ./cmd/dotctl
	CGO_ENABLED=0 GOOS=linux  GOARCH=arm64 go build $(GOFLAGS) -o .dist/dotctl-linux-arm64 ./cmd/dotctl
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build $(GOFLAGS) -o .dist/dotctl-windows-amd64.exe ./cmd/dotctl
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build $(GOFLAGS) -o .dist/dotctl-windows-arm64.exe ./cmd/dotctl

clean:
	rm -rf .dist
