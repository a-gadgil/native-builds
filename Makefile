SHA := $(shell git rev-parse --short HEAD 2>/dev/null || echo "dev")
DIST_DIR := dist

.PHONY: all clean build-go build-python

all: build-go build-python

build-go:
	@mkdir -p $(DIST_DIR)
	cd service-a-go && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../$(DIST_DIR)/service-a-$(SHA) .
	@echo "Built $(DIST_DIR)/service-a-$(SHA)"

build-python:
	@mkdir -p $(DIST_DIR)/stage-b-$(SHA)/wheels
	cp service-b-python/worker.py service-b-python/requirements.txt $(DIST_DIR)/stage-b-$(SHA)/
	python3 -m pip download --quiet -r service-b-python/requirements.txt -d $(DIST_DIR)/stage-b-$(SHA)/wheels
	tar -czf $(DIST_DIR)/service-b-$(SHA).tar.gz -C $(DIST_DIR)/stage-b-$(SHA) .
	rm -rf $(DIST_DIR)/stage-b-$(SHA)
	@echo "Packaged $(DIST_DIR)/service-b-$(SHA).tar.gz"

clean:
	rm -rf $(DIST_DIR)
