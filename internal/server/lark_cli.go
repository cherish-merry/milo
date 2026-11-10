package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// larkConfigDir 是 Milo 内置 lark-cli 的配置目录；localLarkConfigDir 是本机终端（及其他 Agent）
// 使用的 lark-cli 配置目录，没有内置应用时连接器会从这里复用已注册的应用（见 connectors.go）。
// larkBinDir 是 Milo 安装 lark-cli 的私有目录（见 connector_install.go）。
var larkConfigDir, localLarkConfigDir, larkBinDir string

// larkBinaryName 是私有 bin 里 lark-cli 的文件名：Windows 只按 PATHEXT 里的扩展名查找命令。
var larkBinaryName = func() string {
	if runtime.GOOS == "windows" {
		return "lark-cli.exe"
	}
	return "lark-cli"
}()

// Milo 的 lark-cli 不随客户端打包，首次连接飞书时从官方发布页安装。
// 配置与登录保存在数据目录，不改写本机 ~/.lark-cli。
// 环境变量写入后端进程，Milo 自己的调用和任务里的 Claude/Codex 子进程都会继承。
func prepareBuiltinLarkCLI(dataDir string) {
	root := filepath.Join(dataDir, "connectors", "feishu")
	config := filepath.Join(root, "lark-cli")
	if os.MkdirAll(config, 0o700) != nil {
		return
	}
	// 覆盖环境变量前记下本机原来的配置目录；lark-cli 未指定时默认用 ~/.lark-cli。
	// 后端在 Milo 任务里被重启时会继承某个 Milo 的私有目录，那不是本机配置，同样回落到默认目录。
	if localLarkConfigDir == "" {
		localLarkConfigDir = os.Getenv("LARKSUITE_CLI_CONFIG_DIR")
		if strings.HasSuffix(filepath.Clean(localLarkConfigDir), filepath.Join("connectors", "feishu", "lark-cli")) {
			localLarkConfigDir = ""
		}
		if home, err := os.UserHomeDir(); localLarkConfigDir == "" && err == nil {
			localLarkConfigDir = filepath.Join(home, ".lark-cli")
		}
	}
	larkConfigDir = config
	os.Setenv("LARKSUITE_CLI_CONFIG_DIR", config)
	os.Setenv("LARKSUITE_CLI_NO_UPDATE_NOTIFIER", "1")
	os.Setenv("LARKSUITE_CLI_NO_SKILLS_NOTIFIER", "1")
	// 私有 bin 目录始终排在 PATH 最前：Milo 安装的 lark-cli 落在这里，装好后
	// Milo 自己的调用和之后启动的任务立即可见；没装时回落到 PATH 里本机已有的 lark-cli。
	bin := filepath.Join(root, "bin")
	if os.MkdirAll(bin, 0o700) != nil {
		return
	}
	// 先解析覆盖路径再改 PATH，否则 MILO_LARK_CLI=lark-cli 会解析到私有目录里的链接自身。
	override := larkCLIOverride()
	larkBinDir = bin
	os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	link := filepath.Join(bin, larkBinaryName)
	if binary := override; binary != "" && binary != link {
		if current, err := os.Readlink(link); err != nil || current != binary {
			_ = os.Remove(link)
			// Windows 上创建符号链接需要开发者模式或管理员权限，失败时退回硬链接（同一磁盘时可用）。
			if os.Symlink(binary, link) != nil {
				_ = os.Link(binary, link)
			}
		}
	}
}

// larkCLIOverride 是开发时用 MILO_LARK_CLI 指定的 lark-cli，优先于 Milo 安装的版本。
func larkCLIOverride() string {
	value := os.Getenv("MILO_LARK_CLI")
	if value == "" {
		return ""
	}
	path, err := exec.LookPath(value)
	if err != nil {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return abs
}
