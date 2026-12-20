.PHONY: build test vet lint vuln clean docker-build

VERSION ?= develop
BINARY  ?= rcon

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.Version=$(VERSION)" -o $(BINARY) ./cmd/gorcon

test:
	go test -v -race ./...

vet:
	go vet ./...

lint:
	golangci-lint run

vuln:
	govulncheck ./...

docker-build:
	docker build -f build/docker/Dockerfile --build-arg VERSION=$(VERSION) -t ghcr.io/goover-dev/rcon-cli:$(VERSION) .

clean:
	rm -rf $(BINARY) $(BINARY).exe .tmp
