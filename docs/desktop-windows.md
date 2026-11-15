# Windows 客户端

Windows 上有两种用法：开发时用 `scripts/run-windows.ps1` 在浏览器里用；分发给别人时打成 Tauri 桌面安装包。两种都和 macOS 一样，任务在使用者本机运行，需要本机安装并登录 Agent 运行器（Claude Code 或 Codex）。

## 浏览器方式

```powershell
powershell -ExecutionPolicy Bypass -File scripts/run-windows.ps1
```

见 README 的 Windows 一节。在 macOS/Linux 上也可以 `make windows-build` 交叉编译出 `milo.exe`（`WINDOWS_ARCH=arm64` 编 ARM 版）。

## 桌面安装包

结构与 [macOS 桌面客户端](desktop-macos.md) 相同：Tauri 外壳负责窗口，`milo-server.exe` 作为 sidecar 随应用启动，前端嵌在 sidecar 里。和 macOS 不同的地方：

- 安装：NSIS 安装包，装在当前用户下（`%LOCALAPPDATA%\Milo`），不需要管理员权限；没有 WebView2 时安装包会静默下载安装。
- 数据与日志：系统配置固定在 `%USERPROFILE%\.milo`，启动日志是其中的 `client.log`（开发时可用 `MILO_DATA_DIR` 换目录）。任务数据默认也在这里，可在「设置 → 通用 → 数据目录」另选。卸载时勾选“删除应用数据”只清理 WebView2 数据，不会删除 `.milo`。默认目录创建不出来时（例如安全策略限制了未签名程序），客户端会改用 exe 旁边的 `milo-data`；显式指定的 `-data` / `MILO_DATA_DIR` 不会被替换。
- 退出：Windows 没有能发给无控制台进程的 `SIGINT`。外壳关闭 sidecar 的 stdin，后端靠 `-exit-on-stdin-eof` 读到 EOF 后走同一条优雅退出路径（先停掉进行中的回合，再关服务）；12 秒后仍未退出，用 `taskkill /T` 结束整棵进程树。
- 控制台窗口：sidecar 保持控制台子系统，由 Tauri 以无窗口方式启动，它派生的 `claude`、`codex`、`git` 继承这个隐藏的控制台，不会各自弹出黑色窗口。
- 链接与下载：http(s) 链接经 `url.dll` 交给默认浏览器；下载完成后在资源管理器中选中文件。
- PATH：直接读系统和用户环境变量，不需要像 macOS 那样从登录 shell 补齐。

### 构建

在 Windows 上准备 Go、Node.js 和 Rust（[rustup](https://rustup.rs)，MSVC 工具链，需要 Visual Studio 的 C++ 生成工具），然后：

```powershell
powershell -ExecutionPolicy Bypass -File scripts/package-windows.ps1            # x64
powershell -ExecutionPolicy Bypass -File scripts/package-windows.ps1 -Arch arm64
```

产物是 `build/Milo-<版本>-<架构>-setup.exe` 和 `build/先读我-Windows.txt`。`-SkipFrontend` 复用现有 `web/dist`；`MILO_OUT_DIR`、`MILO_MILOHUB_URL`、`MILO_SERVER_URL` 的含义与 macOS 打包脚本相同。安装包未签名，首次运行会被 SmartScreen 拦一下（“更多信息”→“仍要运行”）。

没有 Windows 机器时，可以在 GitHub Actions 里手动运行 **Desktop (Windows)** 工作流（`.github/workflows/desktop-windows.yml`），安装包作为构建产物下载；`MILO_MILOHUB_URL`、`MILO_SERVER_URL` 从仓库变量读取。

Windows 专用的打包配置在 `desktop/src-tauri/tauri.windows.conf.json`，Tauri 构建时会合并进 `tauri.conf.json`。

## Windows 上的差异

- **Agent 运行器**：用 npm/pnpm/yarn 安装的 `claude`、`codex`、`lark-cli` 是 `.cmd` 包装脚本，经 `cmd.exe` 转发时多行参数会被截断、引号和 `%` 会被改写。Milo 会解析这些脚本，直接启动背后的 `node` 入口或原生 exe（见 `internal/platform/command.go`）。原生安装的 `claude.exe` 不受影响。Claude Code 在 Windows 上需要 Git for Windows。
- **命令用的 shell**：自动化和工具命令优先用 Git Bash，没有则用 `cmd.exe`，`MILO_SHELL` 可以指定。
- **飞书连接器**：自动下载官方的 Windows 版 `lark-cli.exe`（zip 包，按 SHA-256 校验）。
- **选择工作空间**：用系统的文件夹选择框（PowerShell + Windows Forms）；选择框打不开时仍可输入绝对路径。
- **信号**：只有 Ctrl+C 能让后端正常退出，没有“有任务时忽略 SIGTERM”的行为。
