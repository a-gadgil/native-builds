APP_NAME := urban-api
VERSION  ?= v0.1.0
DIST_DIR := dist
PKG_NAME := $(APP_NAME)-$(VERSION)-linux-amd64

.PHONY: build package clean

build:
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/$(APP_NAME) ./cmd/server

package: build
	mkdir -p $(DIST_DIR)/$(PKG_NAME)
	cp bin/$(APP_NAME) $(DIST_DIR)/$(PKG_NAME)/
	cp deploy/Caddyfile $(DIST_DIR)/$(PKG_NAME)/
	cp deploy/urban-api.service $(DIST_DIR)/$(PKG_NAME)/
	tar -czf $(DIST_DIR)/$(PKG_NAME).tar.gz -C $(DIST_DIR) $(PKG_NAME)
	rm -rf $(DIST_DIR)/$(PKG_NAME)
	@echo "Built artifact: $(DIST_DIR)/$(PKG_NAME).tar.gz"

clean:
	rm -rf bin $(DIST_DIR)