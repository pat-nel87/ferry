# Ferry build orchestration. Components: router (Go), extension (TypeScript).

ROUTER := router
EXT := extension
DIST := dist

.PHONY: all build build-router build-extension test test-router test-live \
        test-extension fmt vet clean

all: build

build: build-router build-extension

## build-router: cross-compile ferryd and ferry into dist/
build-router:
	mkdir -p $(DIST)
	cd $(ROUTER) && GOOS=darwin GOARCH=arm64 go build -o ../$(DIST)/ferryd-darwin-arm64 ./cmd/ferryd
	cd $(ROUTER) && GOOS=darwin GOARCH=arm64 go build -o ../$(DIST)/ferry-darwin-arm64 ./cmd/ferry
	cd $(ROUTER) && GOOS=darwin GOARCH=amd64 go build -o ../$(DIST)/ferryd-darwin-amd64 ./cmd/ferryd
	cd $(ROUTER) && GOOS=darwin GOARCH=amd64 go build -o ../$(DIST)/ferry-darwin-amd64 ./cmd/ferry
	cd $(ROUTER) && GOOS=linux  GOARCH=arm64 go build -o ../$(DIST)/ferryd-linux-arm64 ./cmd/ferryd
	cd $(ROUTER) && GOOS=linux  GOARCH=arm64 go build -o ../$(DIST)/ferry-linux-arm64 ./cmd/ferry

## build-extension: bundle the VS Code extension
build-extension:
	cd $(EXT) && npm run compile

## test: everything non-live
test: test-router test-extension

test-router:
	cd $(ROUTER) && go test ./...

## test-live: include board-dependent tests (needs UNOQ_LIVE=1 and FERRY_EMBED_ENDPOINT)
test-live:
	cd $(ROUTER) && UNOQ_LIVE=1 go test ./...

test-extension:
	cd $(EXT) && npm run typecheck

fmt:
	cd $(ROUTER) && gofmt -w .

vet:
	cd $(ROUTER) && go vet ./...

clean:
	rm -rf $(DIST) $(ROUTER)/centroids.json
