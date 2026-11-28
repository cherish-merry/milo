BINARY ?= milo

# MILO_SERVER_URL 是内置的推理服务入口（调度服务）：客户端只连它，界面不显示也不能改；本机开发可用同名环境变量覆盖。
# 不设时默认连官方 Milo Cloud（https://service.amilo.top）。是否需要登录、用什么方式由推理服务决定。
# 例如连本机测试服务：make build MILO_SERVER_URL=http://127.0.0.1:8800。
MILO_SERVER_URL ?=
LDFLAGS := $(if $(MILO_SERVER_URL),-X github.com/milo-dev/milo/internal/server.builtinServerURL=$(MILO_SERVER_URL))

.PHONY: build windows-build vet web-install web-build web-dev mac-dmg clean

build:
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/milo

# 在 macOS/Linux 上交叉编译 Windows 版后端；Windows 桌面安装包用 scripts/package-windows.ps1 在 Windows 上打。
WINDOWS_ARCH ?= amd64
windows-build:
	CGO_ENABLED=0 GOOS=windows GOARCH=$(WINDOWS_ARCH) go build -ldflags "$(LDFLAGS)" -o $(BINARY).exe ./cmd/milo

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
	rm -rf $(BINARY) $(BINARY).exe web/dist build internal/webui/dist desktop/src-tauri/target desktop/src-tauri/binaries
