GO :=go
VERSION ?=$(shell git describe --tags --always)
REPO := hub.virtaitech.com/orionx/dev/orionx-k8s-device-plugin
DATE_TAG := $(shell date +%Y%m%d%H%M)
TRIVY := trivy

define push_image
	docker tag ${1} ${1}-$(DATE_TAG)-$(shell docker images --filter="reference=${1}" --quiet)
	docker push ${1}-$(DATE_TAG)-$(shell docker images --filter="reference=${1}" --quiet)
	docker rmi ${1}
endef

define check_image
	if [ -n "`which $(TRIVY)`" ]; then ${TRIVY} image ${1}-$(DATE_TAG)-$(shell docker images --filter="reference=${1}" --quiet); fi
endef

default: build

build:
	@echo "Building..."
	${GO} build -trimpath -ldflags "\
	-X main.version=${VERSION} \
	-X main.date=$(shell date +%Y-%m-%d) \
	-X main.branch=$(shell git rev-parse --abbrev-ref HEAD) \
	-X main.commit=$(shell git rev-parse HEAD)" \
	.

build-arm:
	@echo "Building..."
	GOOS=linux GOARCH=arm64 GOARM=7 CC=aarch64-linux-gnu-gcc CXX=aarch64-linux-gnu-g++ CGO_ENABLED=1 AR=aarch64-linux-gnu-ar ${GO}  build -trimpath -ldflags "\
	-X main.version=${VERSION} \
	-X main.date=$(shell date +%Y-%m-%d) \
	-X main.branch=$(shell git rev-parse --abbrev-ref HEAD) \
	-X main.commit=$(shell git rev-parse HEAD)" \
	.

build-image:
	docker build \
		--build-arg GIT_CREDENTIALS=$(shell grep gitlab.yellow.virtaitech.com ~/.git-credentials) \
		--build-arg VERSION=${VERSION} \
		-t ${REPO}:${VERSION} . -f Dockerfile

build-image-arm:
	docker build \
		--build-arg GIT_CREDENTIALS=$(shell grep gitlab.yellow.virtaitech.com ~/.git-credentials) \
		--build-arg VERSION=${VERSION} \
		-t ${REPO}:${VERSION}-arm . -f Dockerfile-arm64

image: build-image
	$(call push_image,${REPO}:${VERSION})
	$(call check_image,${REPO}:${VERSION})

image-arm: build-image-arm
	$(call push_image,${REPO}:${VERSION}-arm)
	$(call check_image,${REPO}:${VERSION}-arm)

clean:
	rm -f k8s-device-plugin
