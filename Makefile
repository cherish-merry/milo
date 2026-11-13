BINARY ?= milo
MILOHUB_BINARY ?= milohub-server
GATEWAY_BINARY ?= milo-gateway

# MILO_SERVER_URL 是默认的团队推理服务地址：连接推理服务时预先填好，用户可以改；
# 是否需要登录、用什么方式由推理服务决定。例如 make build MILO_SERVER_URL=http://127.0.0.1:8800。
MILO_SERVER_URL ?=
LDFLAGS := $(if $(MILO_SERVER_URL),-X github.com/milo-dev/milo/internal/server.builtinServerURL=$(MILO_SERVER_URL))

.PHONY: build windows-build milohub-build gateway-build vet web-install web-build web-dev mac-dmg clean

build:
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/milo

# 在 macOS/Linux 上交叉编译 Windows 版后端；Windows 桌面安装包用 scripts/package-windows.ps1 在 Windows 上打。
WINDOWS_ARCH ?= amd64
windows-build:
	CGO_ENABLED=0 GOOS=windows GOARCH=$(WINDOWS_ARCH) go build -ldflags "$(LDFLAGS)" -o $(BINARY).exe ./cmd/milo

milohub-build:
	go build -o $(MILOHUB_BINARY) ./cmd/milohub

gateway-build:
	go build -o $(GATEWAY_BINARY) ./cmd/gateway

vet:
	go vet ./...

web-install:
	npm --prefix web ci

web-build:
	npm --prefix web run build

web-dev: build
	@./$(BINARY) serve -data .milo-data -project . & server_pid=$$!; trap 'kill $$server_pid 2>/dev/null; wait $$server_pid 2>/dev/null' EXIT INT TERM; npm --prefix web run dev

mac-dmg:
	./scripts/package-mac.sh

clean:
	rm -rf $(BINARY) $(BINARY).exe $(MILOHUB_BINARY) $(GATEWAY_BINARY) web/dist build internal/webui/dist desktop/src-tauri/target desktop/src-tauri/binaries
