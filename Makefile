IMAGE ?= aryanmaurya1/kluster
TAG ?= latest
PLATFORMS ?= linux/amd64,linux/arm64

.PHONY: test check build docker-build docker-push docker-buildx

test:
	go test -race ./...

check:
	npm --prefix web run check
	go vet ./...

build:
	npm --prefix web run build
	CGO_ENABLED=0 go build -ldflags="-s -w" -o kluster .

docker-build:
	docker build -t $(IMAGE):$(TAG) .

docker-push: docker-build
	docker push $(IMAGE):$(TAG)

docker-buildx:
	docker buildx build --platform $(PLATFORMS) -t $(IMAGE):$(TAG) --push .
