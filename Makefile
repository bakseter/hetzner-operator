CONTROLLER_GEN ?= $(shell pwd)/bin/controller-gen
CONTROLLER_TOOLS_VERSION ?= v0.19.0

.PHONY: all
all: build

.PHONY: build
build: fmt vet
	go build -o bin/manager ./cmd/manager

.PHONY: test
test: fmt vet
	go test ./... -coverprofile coverage.out

.PHONY: fmt
fmt:
	go fmt ./...

.PHONY: vet
vet:
	go vet ./...

.PHONY: manifests
manifests: controller-gen
	$(CONTROLLER_GEN) object:headerFile="" paths="./api/..."
	$(CONTROLLER_GEN) crd paths="./api/..." output:crd:artifacts:config=charts/hetzner-operator/crds

.PHONY: controller-gen
controller-gen:
	@test -x $(CONTROLLER_GEN) || GOBIN=$(shell pwd)/bin go install sigs.k8s.io/controller-tools/cmd/controller-gen@$(CONTROLLER_TOOLS_VERSION)
