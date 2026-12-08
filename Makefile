SHA := $(shell git rev-parse --short HEAD 2>/dev/null || echo "dev")
DIST_DIR := dist

.PHONY: all clean build-go build-python build-qcommerce

all: build-go build-python build-qcommerce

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

build-qcommerce:
	@mkdir -p $(DIST_DIR)
	cd qcommerce/hop1-gateway-go && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../../$(DIST_DIR)/qc-hop1-gateway-$(SHA) .
	cd qcommerce/hop3-inventory-go && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../../$(DIST_DIR)/qc-hop3-inventory-$(SHA) .
	cd qcommerce/hop5-orders-go && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../../$(DIST_DIR)/qc-hop5-orders-$(SHA) .
	@mkdir -p $(DIST_DIR)/stage-qc-hop2-$(SHA)/wheels
	cp qcommerce/hop2-darkstore-py/app.py qcommerce/hop2-darkstore-py/requirements.txt $(DIST_DIR)/stage-qc-hop2-$(SHA)/
	python3 -m pip download --quiet -r qcommerce/hop2-darkstore-py/requirements.txt -d $(DIST_DIR)/stage-qc-hop2-$(SHA)/wheels
	tar -czf $(DIST_DIR)/qc-hop2-darkstore-$(SHA).tar.gz -C $(DIST_DIR)/stage-qc-hop2-$(SHA) .
	rm -rf $(DIST_DIR)/stage-qc-hop2-$(SHA)
	@mkdir -p $(DIST_DIR)/stage-qc-hop4-$(SHA)
	cp qcommerce/hop4-payment-py/app.py $(DIST_DIR)/stage-qc-hop4-$(SHA)/
	tar -czf $(DIST_DIR)/qc-hop4-payment-$(SHA).tar.gz -C $(DIST_DIR)/stage-qc-hop4-$(SHA) .
	rm -rf $(DIST_DIR)/stage-qc-hop4-$(SHA)
	@echo "Built all 5 qcommerce artifacts for $(SHA)"

clean:
	rm -rf $(DIST_DIR)
