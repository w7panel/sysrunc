.PHONY: build build-oci-adapter test chart package-chart build-image push-zpk full check-release check-git-tag publish-git-tag ensure-zpk

BIN_DIR := dist/bin/generic
CHART_DIR := charts/sysrunc
CHART_NAME := $(shell sed -n 's/^name:[[:space:]]*//p' $(CHART_DIR)/Chart.yaml | head -n 1 | tr -d '"')
CHART_VERSION := $(shell sed -n 's/^version:[[:space:]]*//p' $(CHART_DIR)/Chart.yaml | head -n 1 | tr -d '"')
CHART_OUTPUT := dist/charts
VERSION ?= $(CHART_VERSION)
CHART_PACKAGE := $(CHART_OUTPUT)/$(CHART_NAME)-$(VERSION).tgz
PUBLISH_GIT_TAG ?= true
COMMIT := $(shell git rev-parse --short HEAD)
IMAGE_REPO ?= ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc
IMAGE_TAG ?= v$(VERSION)
CHART_IMAGE_REPO ?=
CHART_IMAGE_TAG ?=
ALPINE_BASE_IMAGE ?= docker.cnb.cool/i0358/docker-images-chrom/alpine:3.20
ZPK_NAME ?= w7panel-sysrunc
ZPK_HOST ?= zpk.idc.w7.com
ZPK_BIN ?= /usr/local/bin/zpk
ZPK_DOWNLOAD_URL ?= https://github.com/w7panel/w7panel-zpk/releases/download/latest/zpk_linux_amd64_v2
ZPK_PROXY_URL ?= $(if $(filter https://gh-proxy.org/%,$(ZPK_DOWNLOAD_URL)),$(ZPK_DOWNLOAD_URL),https://gh-proxy.org/$(ZPK_DOWNLOAD_URL))

build: build-oci-adapter
	mkdir -p $(BIN_DIR)
	go build -tags seccomp -ldflags '-linkmode external -extldflags -static' -o $(BIN_DIR)/sysrunc github.com/opencontainers/runc
	cd fs && go build -ldflags '-linkmode external -extldflags -static -X main.version=$(VERSION) -X main.commitId=$(COMMIT)' -o ../$(BIN_DIR)/sysrunc-fs ./cmd/sysrunc-fs
	cd fs && go build -ldflags '-linkmode external -extldflags -static' -o ../$(BIN_DIR)/sysrunc-fd-broker ./cmd/sysrunc-fd-broker
	cd admission && go build -ldflags '-X main.version=$(VERSION) -X main.revision=$(COMMIT)' -o ../$(BIN_DIR)/sysrunc-admission ./cmd/sysrunc-admission
	cd snapshotter && CGO_ENABLED=0 go build -ldflags '-X github.com/w7panel/sysrunc/snapshotter/cmd/sysrunc-snapshotter/version.Version=$(VERSION) -X github.com/w7panel/sysrunc/snapshotter/cmd/sysrunc-snapshotter/version.Revision=$(COMMIT)' -o ../$(BIN_DIR)/sysrunc-snapshotter ./cmd/sysrunc-snapshotter

# 适配器工具均由 FS 模块构建；上游运行时在调用时选择。
build-oci-adapter:
	mkdir -p $(BIN_DIR)
	cd fs && CGO_ENABLED=0 go build -trimpath -o ../$(BIN_DIR)/sysrunc-runtime-config ./cmd/sysrunc-runtime-config
	cd fs && CGO_ENABLED=0 go build -trimpath -o ../$(BIN_DIR)/sysrunc-oci-runtime ./cmd/sysrunc-oci-runtime
	cd fs && CGO_ENABLED=0 go build -trimpath -o ../$(BIN_DIR)/sysrunc-oci-prep ./cmd/sysrunc-oci-prep
	cd fs && CGO_ENABLED=0 go build -trimpath -o ../$(BIN_DIR)/sysrunc-oci-hook ./cmd/sysrunc-oci-hook
	cd fs && CGO_ENABLED=0 go build -trimpath -o ../$(BIN_DIR)/sysrunc-oci-shim ./cmd/sysrunc-oci-shim
	cd fs && CGO_ENABLED=0 go build -trimpath -o ../$(BIN_DIR)/sysrunc-shim-proxy ./cmd/sysrunc-shim-proxy

test:
	@for module in admission fs snapshotter pkg/*; do \
		[ ! -f "$$module/go.mod" ] || (cd "$$module" && go test ./...) || exit; \
	done

chart:
	helm lint $(CHART_DIR) --set installMode=host
	helm template w7panel-sysrunc $(CHART_DIR) --set installMode=host >/dev/null
	helm template w7panel-sysrunc $(CHART_DIR) --set installMode=nested >/dev/null

check-release:
	@test -n "$(CHART_NAME)" && test -n "$(CHART_VERSION)" || { echo 'Chart.yaml needs name and version' >&2; exit 2; }
	@test -n "$(VERSION)" || { echo 'Set VERSION or Chart.yaml version' >&2; exit 2; }
	@for tool in helm docker curl; do command -v "$$tool" >/dev/null || { echo "Missing $$tool" >&2; exit 2; }; done
	@test -n "$${ZPK_DOCKER_PASSWORD:-$${ZPK_IDC_PASSWORD:-$${PASSWORD:-}}}" || { echo 'Set ZPK_DOCKER_PASSWORD, ZPK_IDC_PASSWORD or PASSWORD' >&2; exit 2; }

check-git-tag:
	@case "$(PUBLISH_GIT_TAG)" in true|false) ;; *) echo 'PUBLISH_GIT_TAG must be true or false' >&2; exit 2;; esac
	@if test "$(PUBLISH_GIT_TAG)" = true; then bash scripts/release-git-tag.sh check "$(VERSION)"; fi

publish-git-tag:
	@if test "$(PUBLISH_GIT_TAG)" = true; then bash scripts/release-git-tag.sh publish "$(VERSION)"; fi

ensure-zpk:
	@set -eu; if ! test -x "$(ZPK_BIN)"; then \
		mkdir -p "$(dir $(ZPK_BIN))"; \
		curl -fsSL --retry 3 --connect-timeout 10 --max-time 120 -o "$(ZPK_BIN).tmp" "$(ZPK_PROXY_URL)"; \
		chmod +x "$(ZPK_BIN).tmp" && mv "$(ZPK_BIN).tmp" "$(ZPK_BIN)"; \
	fi
	@"$(ZPK_BIN)" app --help >/dev/null || { echo 'ZPK_BIN must point to the v2 CLI with app support' >&2; exit 2; }

package-chart: chart
	mkdir -p $(CHART_OUTPUT)
	@set -eu; \
	chart_dir="$(CHART_DIR)"; \
	if test -n "$(CHART_IMAGE_REPO)" || test -n "$(CHART_IMAGE_TAG)"; then \
		stage_dir=$$(mktemp -d); \
		trap 'rm -rf "$$stage_dir"' EXIT; \
		cp -a "$(CHART_DIR)" "$$stage_dir/$(CHART_NAME)"; \
		chart_dir="$$stage_dir/$(CHART_NAME)"; \
		values_file="$$chart_dir/values.yaml"; \
		if test -n "$(CHART_IMAGE_REPO)"; then \
			test "$$(grep -c '^    repository:' "$$values_file")" -eq 1 || { echo 'Expected one installer image repository' >&2; exit 2; }; \
			sed -i 's|^    repository:.*|    repository: $(CHART_IMAGE_REPO)|' "$$values_file"; \
		fi; \
		if test -n "$(CHART_IMAGE_TAG)"; then \
			test "$$(grep -c '^    tag:' "$$values_file")" -eq 1 || { echo 'Expected one installer image tag' >&2; exit 2; }; \
			sed -i 's|^    tag:.*|    tag: "$(CHART_IMAGE_TAG)"|' "$$values_file"; \
		fi; \
	fi; \
	helm package "$$chart_dir" --destination $(CHART_OUTPUT) --version "$(VERSION)" --app-version "$(VERSION)"

build-image: build
	docker build --platform linux/amd64 --build-arg sys_arch=amd64 --build-arg sysrunc_version=$(VERSION) --build-arg ALPINE_BASE_IMAGE=$(ALPINE_BASE_IMAGE) -f deploy/Dockerfile.sysrunc-k3s -t $(IMAGE_REPO):$(IMAGE_TAG) .
	docker push $(IMAGE_REPO):$(IMAGE_TAG)

push-zpk: ensure-zpk
	@test -f "$(CHART_PACKAGE)" || { echo 'Run make package-chart first' >&2; exit 2; }
	@test -n "$${ZPK_DOCKER_PASSWORD:-$${ZPK_IDC_PASSWORD:-$${PASSWORD:-}}}" || { echo 'Set ZPK_DOCKER_PASSWORD, ZPK_IDC_PASSWORD or PASSWORD' >&2; exit 2; }
	@set -eu; \
	publish_dir=$$(mktemp -d); \
	trap 'rm -rf "$$publish_dir"' EXIT; \
	export XDG_CONFIG_HOME="$$publish_dir/config"; \
	mkdir -p "$$XDG_CONFIG_HOME" "$$publish_dir/helm"; \
	tar -xzf "$(CHART_PACKAGE)" -C "$$publish_dir/helm"; \
	"$(ZPK_BIN)" login --username="$${ZPK_DOCKER_USERNAME:-w7admin}" --password="$${ZPK_DOCKER_PASSWORD:-$${ZPK_IDC_PASSWORD:-$${PASSWORD:-}}}" --host="$(ZPK_HOST)"; \
	"$(ZPK_BIN)" app pull "$(ZPK_NAME)" --path="$$publish_dir/app"; \
	"$(ZPK_BIN)" app update helm --path="$$publish_dir/app" --dir="$$publish_dir/helm"; \
	"$(ZPK_BIN)" app push --path="$$publish_dir/app" --publish

.NOTPARALLEL: full
full: CHART_IMAGE_REPO = $(IMAGE_REPO)
full: CHART_IMAGE_TAG = $(IMAGE_TAG)
full: check-release check-git-tag ensure-zpk package-chart build-image push-zpk publish-git-tag
