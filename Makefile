IMAGE ?= postmark-stats-exporter:latest

.PHONY: docker-build
docker-build:
	docker build -t $(IMAGE) .

.PHONY: help
help:
	@echo "Targets: docker-build (IMAGE=$(IMAGE))"
