.PHONY: build clean

build:
	mkdir -p dist
	CGO_ENABLED=0 go build -ldflags="-s -w" -o dist/order-api ./cmd/api
	CGO_ENABLED=0 go build -ldflags="-s -w" -o dist/order-worker ./cmd/worker

clean:
	rm -rf dist