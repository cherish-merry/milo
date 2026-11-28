# macOS 桌面客户端（dmg）

Milo 的 macOS 桌面客户端：Tauri 负责原生窗口，Go 后端作为 sidecar 随应用启动，前端构建产物嵌在 Go 二进制里由它自己提供。客户端不改变执行模型，任务仍在使用者本机运行，仍需要本机安装并登录 Agent 运行器。

## 结构

```
Milo.app
└── Contents/MacOS
    ├── milo-desktop   Tauri 外壳：原生窗口、菜单、单实例、生命周期
    └── milo-server    Go 后端 sidecar：内嵌前端 + /api
```

启动顺序：外壳先开窗口显示加载页 → 拉起 `milo-server app -no-open -exit-on-stdin-eof` → 后端在 `127.0.0.1` 的随机空闲端口监听并打印地址 → 外壳解析该地址并把窗口导航过去。界面与 `/api` 同源，后端严格的同源校验照常生效。

退出：

- 正常退出（Cmd+Q 或关闭窗口）：外壳先隐藏窗口，给 sidecar 发 `SIGINT`（等同终端里的 Ctrl+C）。后端先取消进行中的任务回合（结束其进程组并记录取消），再关闭服务、释放端口和数据目录锁。外壳最多等 12 秒（须长于后端停止回合的等待上限），仍未退出才 `SIGKILL`。
- 外壳异常退出（崩溃、被强杀）：sidecar 的 stdin 写端只在外壳手里，外壳一退出内核就会关闭它；`-exit-on-stdin-eof` 让后端读到 EOF 后给自己发 `SIGINT`，走同一条优雅退出路径，不会残留占着数据目录锁。这个参数只能由保持 stdin 打开的父进程传入，stdin 为 `/dev/null` 时会立即退出。
- 界面打开后 sidecar 意外退出：窗口回到加载页，显示退出码和后端最后一行输出，提示重新打开应用。

- 链接与下载：`target=_blank` 链接和 `window.open` 不在应用内开窗口，http(s) 地址交给系统默认浏览器，其他协议一律拒绝；下载（产出物下载、Flow 导出等 blob 下载）存到"下载"文件夹，重名时追加 ` (n)`，不覆盖已有文件，完成后在访达中选中该文件。应用内导航到后端地址的行为不变。
- 单实例：Tauri 侧用 `single-instance` 插件聚焦已有窗口，Go 侧用数据目录上的文件锁兜底，两层都不会起第二个服务。
- 数据与日志：系统配置固定在 `~/.milo`，启动日志在该目录的 `client.log`（开发时可用 `MILO_DATA_DIR` 换目录）。任务数据默认也在这里，可在「设置 → 通用 → 数据目录」另选。任务默认在数据目录下的私有工作目录执行，使用者可在界面里另选工作空间。
- PATH：Finder 启动的应用只有最小 PATH，sidecar 会执行一次登录 shell 取 `PATH` 并与常见目录合并，否则 `claude`、`codex` 这类 CLI 会被判定为未安装。`lark-cli` 不随应用打包：用户首次连接飞书时从飞书官方发布页下载并校验，放进数据目录的 `connectors/feishu/bin/`，后端把这个目录放在 PATH 最前面。
- 后端启动失败时，窗口的加载页会显示后端最后一行输出，便于定位。

## 构建

一次性准备 Rust 工具链（Tauri 需要）：

```bash
curl https://sh.rustup.rs -sSf | sh
rustup target add aarch64-apple-darwin x86_64-apple-darwin
```

然后：

```bash
make mac-dmg
```

产物在 `build/Milo-<版本>.dmg`，内含 `Milo.app`、`Applications` 快捷方式和 `先读我.txt`。脚本是 `scripts/package-mac.sh`：

| 变量 | 作用 |
| --- | --- |
| `SKIP_FRONTEND=1` | 跳过 `npm run build`，复用现有 `web/dist` |
| `MILO_SIGN_IDENTITY` | Developer ID 签名身份，默认 ad-hoc 签名 |
| `MILO_NOTARY_PROFILE` | `notarytool` 钥匙串配置名，设置后提交公证并装订 |
| `MILO_OUT_DIR` | 输出目录，默认 `build/` |
| `MILO_MILOHUB_URL` | 内置 MiloHub 地址。设置后用户不用配置就能安装 MiloHub 上的技能；不设置时需先在“设置 → 通用 → MiloHub”里填写 |
| `MILO_SERVER_URL` | 内置的推理服务入口（调度服务），不设时默认官方 Milo Cloud `https://service.amilo.top`。客户端只连它，界面不显示也不能改；不登录也能使用 Milo 的本机功能，连接推理服务时怎么认证（Google 登录 / 管理员分配的令牌）由服务端决定。见 [远程推理 · 登录](remote-inference.md#登录-milo) |

飞书应用的 App ID / App Secret 是用户自己的本地数据：在「连接器 → 飞书」里复用本机 lark-cli 已注册的应用或扫码注册一个，只保存在本机 lark-cli 配置里，不打进安装包。

流程：构建前端 → 复制 `web/dist` 到 `internal/webui/dist` → 用 `-tags miloui` 编译 arm64 / x86_64 两份 sidecar 并 `lipo` 出 universal（Tauri 分架构编译时三份都要在）→ `tauri build --target universal-apple-darwin` → 签名 sidecar 与 bundle → `hdiutil` 生成 dmg。

版本号以 `desktop/src-tauri/tauri.conf.json` 的 `version` 为准。脚本用 `-ldflags -X main.buildVersion=<版本>-<提交>` 把构建标识写进 sidecar（已跟踪文件有未提交改动时提交号带 `-dirty`），`client.log` 每次启动的标题行会带上它。

开发时不受影响：不带 `miloui` 标签编译的 `milo serve` 不含前端资源，非 `/api` 路径返回构建提示，仍按 README 的两终端方式配合 `npm run dev`。

## 分发须知

- **签名**：默认只有 ad-hoc 签名，使用者首次打开会被 Gatekeeper 拦住，需要在"系统设置 > 隐私与安全性"点"仍要打开"，或执行 `xattr -dr com.apple.quarantine /Applications/Milo.app`。要免除这一步，需用 Developer ID 签名并公证。
- **运行器**：`claude` / `codex` 不能随 dmg 分发，使用者必须自行安装并完成登录认证。
- **模型用量**：任务实际调用模型，用的是使用者自己的运行器账号与额度。

## 热更新

Tauri 官方 `updater` 插件可以做整包热更新，当前**没有接入**，因为它依赖两样现在还没有的东西：

1. 一个可公开访问的更新源（`latest.json` + 更新包，放 GitHub Releases 或自建 OSS/CDN 都行）。
2. 一对更新签名密钥（`tauri signer generate`）。公钥写进 `tauri.conf.json`，私钥只在打包机上用，更新包没有正确签名客户端会拒绝安装。

接入后的行为：客户端启动时查更新源，有新版就后台下载整包并在重启后替换。注意 macOS 上仍是整包替换，未公证的包更新后首次打开可能再次被 Gatekeeper 拦。

如果只想更新界面而不重装应用，还有一条更轻的路：把前端资源从二进制里挪出来，改为后端从数据目录加载并支持在线拉取新版本。这样前端改动可以秒级生效，但 Go 侧逻辑变更仍然要走整包更新。
