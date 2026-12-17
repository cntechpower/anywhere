GO ?= go
DOCKER ?= docker
GO_PKG := ./...
GO_BASE ?= golang:1.22-bullseye
# 构建镜像必须用 bullseye（glibc 2.31）而不是默认的 bookworm（glibc 2.36）：
# CGO_ENABLED=1 编出的二进制会动态链接 glibc，bookworm 产物要求 GLIBC_2.32+，
# 在 Ubuntu 20.04（glibc 2.31）的云服务器上直接 `version GLIBC_2.34 not found`
# 启动失败（2026-11-27 踩过，回滚后换 bullseye 才成功）。
GO_IMAGE ?= golang:1.22-bullseye
# 目标平台。默认 linux/amd64（云服务器基本都是 x86_64）；
# 在 Apple Silicon 上不加这个会构建出 arm64 二进制，传到 x86 服务器直接
# `Syntax error: word unexpected`（2026-11-14 踩过）。
GO_PLATFORM ?= linux/amd64
GO_MOD_CACHE_VOLUME ?= anywhere-go-mod-cache
GOPROXY ?= https://goproxy.cn,direct
E2E_PROJECT ?= anywhere-e2e

BIN_DIR := bin
CREDENTIAL_DIR := credential

VERSION := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
GIT_BRANCH := $(shell git rev-parse --abbrev-ref HEAD 2>/dev/null || echo dev)
LDFLAGS := -ldflags "-X 'main.version=$(GIT_BRANCH) $(VERSION)'"

# Certificate generation. The CN must match the agent --tls-server-name flag and
# the SAN must cover every host/IP used to reach the server.
CERT_CN ?= anywhere.local
CERT_SAN ?= DNS:anywhere.local,DNS:localhost,IP:127.0.0.1
CERT_DAYS ?= 825

default: build

.PHONY: help build build_server build_agent build_cli test race vet fmt clean newkey rpc api ui build_ci docker_build build_linux docker_test docker_test_clean

help:
	@echo "targets:"
	@echo "  build          build server, agent, and anywherectl binaries into $(BIN_DIR)/"
	@echo "  build_server   build $(BIN_DIR)/anywhered"
	@echo "  build_agent    build $(BIN_DIR)/anywhere"
	@echo "  build_cli      build $(BIN_DIR)/anywherectl"
	@echo "  test           go test ./..."
	@echo "  race           go test -race ./..."
	@echo "  vet            go vet ./..."
	@echo "  fmt            gofmt the hand written Go files"
	@echo "  newkey         regenerate TLS certificates (CA, server, client, http)"
	@echo "  rpc            regenerate protobuf code"
	@echo "  api            regenerate swagger server code"
	@echo "  ui             build the frontend into ./static"
	@echo "  build_linux    cross-build Linux binaries for the container E2E"
	@echo "  docker_test    run the container end-to-end test (TCP/UDP/MySQL/UI)"
	@echo "  docker_test_clean  stop and remove the E2E containers/network"
	@echo "  clean          remove build artifacts"

build_server:
	@mkdir -p $(BIN_DIR)
	$(GO) build $(LDFLAGS) -o $(BIN_DIR)/anywhered server/main.go

build_agent:
	@mkdir -p $(BIN_DIR)
	$(GO) build $(LDFLAGS) -o $(BIN_DIR)/anywhere agent/main.go

build_cli:
	@mkdir -p $(BIN_DIR)
	$(GO) build $(LDFLAGS) -o $(BIN_DIR)/anywherectl ./cmd/anywherectl

build: build_server build_agent build_cli

test:
	$(GO) test -count=1 $(GO_PKG)

race:
	$(GO) test -count=1 -race $(GO_PKG)

vet:
	$(GO) vet $(GO_PKG)

fmt:
	gofmt -w $$(git ls-files '*.go' | grep -v -e 'api/restapi' -e 'rpc/definitions')

build_ci: vet race build_server build_agent build_cli

# Generates a CA and the server/client/http certificates used for mutual TLS.
# The server certificate carries both serverAuth and clientAuth EKUs because the
# local CLI reuses it as a client certificate.
newkey:
	@mkdir -p $(CREDENTIAL_DIR)
	rm -rf $(CREDENTIAL_DIR)/*
	openssl genrsa -out $(CREDENTIAL_DIR)/ca.key 2048
	openssl req -x509 -new -nodes -key $(CREDENTIAL_DIR)/ca.key -days 3650 \
		-out $(CREDENTIAL_DIR)/ca.crt -subj "/CN=anywhere-ca" \
		-addext "basicConstraints=critical,CA:TRUE" \
		-addext "keyUsage=critical,keyCertSign,cRLSign"
	openssl genrsa -out $(CREDENTIAL_DIR)/server.key 2048
	openssl req -new -key $(CREDENTIAL_DIR)/server.key -out $(CREDENTIAL_DIR)/server.csr -subj "/CN=$(CERT_CN)"
	printf 'subjectAltName=%s\nextendedKeyUsage=serverAuth,clientAuth\nkeyUsage=digitalSignature,keyEncipherment\nbasicConstraints=CA:FALSE\n' '$(CERT_SAN)' > $(CREDENTIAL_DIR)/server.ext
	openssl x509 -req -in $(CREDENTIAL_DIR)/server.csr -CA $(CREDENTIAL_DIR)/ca.crt -CAkey $(CREDENTIAL_DIR)/ca.key \
		-CAcreateserial -out $(CREDENTIAL_DIR)/server.crt -days $(CERT_DAYS) -extfile $(CREDENTIAL_DIR)/server.ext
	openssl genrsa -out $(CREDENTIAL_DIR)/client.key 2048
	openssl req -new -key $(CREDENTIAL_DIR)/client.key -out $(CREDENTIAL_DIR)/client.csr -subj "/CN=anywhere-client"
	printf 'extendedKeyUsage=clientAuth\nkeyUsage=digitalSignature,keyEncipherment\nbasicConstraints=CA:FALSE\n' > $(CREDENTIAL_DIR)/client.ext
	openssl x509 -req -in $(CREDENTIAL_DIR)/client.csr -CA $(CREDENTIAL_DIR)/ca.crt -CAkey $(CREDENTIAL_DIR)/ca.key \
		-CAcreateserial -out $(CREDENTIAL_DIR)/client.crt -days $(CERT_DAYS) -extfile $(CREDENTIAL_DIR)/client.ext
	openssl genrsa -out $(CREDENTIAL_DIR)/http.key 2048
	openssl req -new -key $(CREDENTIAL_DIR)/http.key -out $(CREDENTIAL_DIR)/http.csr -subj "/CN=$(CERT_CN)"
	printf 'subjectAltName=%s\nextendedKeyUsage=serverAuth\nkeyUsage=digitalSignature,keyEncipherment\nbasicConstraints=CA:FALSE\n' '$(CERT_SAN)' > $(CREDENTIAL_DIR)/http.ext
	openssl x509 -req -in $(CREDENTIAL_DIR)/http.csr -CA $(CREDENTIAL_DIR)/ca.crt -CAkey $(CREDENTIAL_DIR)/ca.key \
		-CAcreateserial -out $(CREDENTIAL_DIR)/http.crt -days $(CERT_DAYS) -extfile $(CREDENTIAL_DIR)/http.ext
	rm -f $(CREDENTIAL_DIR)/*.csr $(CREDENTIAL_DIR)/*.ext $(CREDENTIAL_DIR)/*.srl
	@echo "certificates written to $(CREDENTIAL_DIR)/"

rpc:
	protoc --go_out=. --go_opt=paths=source_relative \
		--go-grpc_out=. --go-grpc_opt=paths=source_relative \
		server/api/rpc/definitions/*.proto agent/rpc/definitions/*.proto

# Generated with go-swagger v0.30.5. The --name flag matters: without it the
# generator derives the API type from the spec title and renames the package.
SWAGGER ?= swagger
api:
	$(SWAGGER) generate server -t server/api/http/api --name AnywhereServer --exclude-main -f server/api/http/definition/anywhere.yml

ui:
	cd front-end && npm ci && npm run build
	rm -rf static
	mv front-end/build static

# Linux binaries used by the runtime images. CGO is required by the SQLite
# driver, so the build runs inside the official Go Debian image.
build_linux:
	@mkdir -p bin/linux
	$(DOCKER) run --rm --platform $(GO_PLATFORM) -v "$(CURDIR)":/src -w /src \
		-e GOPROXY=$(GOPROXY) -e GOSUMDB=off \
		-v $(GO_MOD_CACHE_VOLUME):/go/pkg/mod \
		-v anywhere-go-build-cache:/root/.cache/go-build \
		$(GO_IMAGE) sh -c 'CGO_ENABLED=1 go build -o bin/linux/anywhered server/main.go && CGO_ENABLED=1 go build -o bin/linux/anywhere agent/main.go && CGO_ENABLED=0 go build -o bin/linux/anywherectl ./cmd/anywherectl'

docker_test:
	E2E_PROJECT=$(E2E_PROJECT) ./test/e2e/run.sh

docker_test_clean:
	$(DOCKER) compose -p $(E2E_PROJECT) -f test/composefiles/docker-compose.yml down -v --remove-orphans

docker_build: build_linux ui
	$(DOCKER) build -t anywhered:$(VERSION) -f docker-build/Dockerfile.server .
	$(DOCKER) build -t anywhere:$(VERSION) -f docker-build/Dockerfile.agent .

clean:
	rm -rf $(BIN_DIR)
	rm -rf static
	rm -f *.tar.gz
