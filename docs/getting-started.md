# 快速上手

本文介绍如何从源码构建并启动 Milo、完成第一个任务，以及使用时需要了解的安全边界。项目概览见 [README](../README.zh-CN.md)。

## 安装与启动

### 1. 准备环境

- Go 1.26 或更高版本、Make；Node.js 24.15 或更高的 24.x 版本、npm。
- 安装所选运行器：[Claude Code](https://code.claude.com/docs/en/setup)（`claude`）或 Codex CLI（`codex`），并在**启动后端的环境**中完成认证、配置和 PATH 设置。
- Claude Code 需支持当前适配器的流式协议与 `auto` 权限模式；Codex 需支持 `exec` / `exec resume`。设置页会探测能力，安装成功不等于所有能力均可用。

使用 Claude Code 时可先用 `claude auth status` 检查认证，未登录时执行 `claude auth login`。原生模式继承 CLI 的模型与连接配置，不要求固定模型 ID；也可在设置页按运行器配置模型或自定义连接。实际模型调用会产生用量。

### 2. 安装并启动

以下命令均从仓库根目录运行：

```bash
make build
npm --prefix web ci
```

终端一（后端）：

```bash
mkdir -p "$HOME/.local/share/milo"
./milo serve -data "$HOME/.local/share/milo" -project . -port 8766
```

终端二（前端）：

```bash
npm --prefix web run dev
```

打开 **http://localhost:1420**。前端默认 1420，端口被占用会报错，不会自动切换。后端仅在成功绑定端口后打印就绪消息。

前端 `--port`、后端 `-port`、代理目标 `MILO_API_TARGET` 独立配置。端口冲突时不要停止不认识的进程，可换成：

```bash
# 终端一
./milo serve -data "$HOME/.local/share/milo" -project . -port 8888
# 终端二
MILO_API_TARGET=http://127.0.0.1:8888 npm --prefix web run dev -- --port 1421
```

此时打开 http://localhost:1421。环境变量与 npm 命令放在同一行，或先 `export`；单独设置未导出的 shell 变量不会传给前端。代理目标填后端根地址，不带 `/api`；命令行环境变量优先于 `web/.env`。修改目标后重启前端。它不会启动后端或修改后端端口，只改前端端口无需设置它。

浏览器默认走同源 `/api`，Vite 默认代理到 `http://127.0.0.1:8766`（与 `milo serve` 默认端口一致）。后端只接受本机同源请求，请保持 `VITE_API_URL` 未设置：跨源直连后端会被拒绝（403）。连接失败时检查实际端口：

```bash
curl -fsS http://127.0.0.1:8888/api/health
curl -fsS http://localhost:1421/api/health
```

两者应返回 Milo 健康状态 JSON。后端正常而前端失败时检查代理；`404` 也可能是连到了其他服务。

### 可选：启动 FlowHub

FlowHub 是可独立部署的 Flow 和技能分享与下载服务，不依赖 Docker：

```bash
make flowhub-build
FLOWHUB_PUBLISH_TOKEN=change-me ./flowhub-server -data "$HOME/.local/share/flowhub" -port 8770
```

启动 Milo 时连接 FlowHub：

```bash
FLOWHUB_URL=http://127.0.0.1:8770 FLOWHUB_TOKEN=change-me \
  ./milo serve -data "$HOME/.local/share/milo" -project . -port 8766
```

Flow 库会出现“本地 / FlowHub”两个来源。远端版本不可覆盖；下载和更新必须由用户明确触发，已经创建的任务继续使用原 Flow 快照。技能页同样分“本地 / FlowHub”：可以从 FlowHub 预览并安装技能（安装到通用、仅 Claude Code 或仅 Codex，同名时确认后覆盖），也可以把本地技能发布到 FlowHub。详见 [FlowHub 文档](flowhub.md)。

### 可选：连接飞书

“插件 → 连接器”里目前提供飞书一个连接器，基于飞书官方命令行工具 `lark-cli`。连接后所有任务都会被告知可以用 `lark-cli` 以你的身份操作飞书，输入框底部显示飞书图标；连接器里的示例用法会新建任务并填好文字，确认后再发送。

- **安装**：本机找不到 `lark-cli` 时飞书显示“安装并连接”。点击后 Milo 从飞书官方 GitHub 发布页（失败时用 npmmirror 镜像）下载固定版本，按代码里登记的 SHA-256 校验后放进 `<数据目录>/connectors/feishu/bin/`，只需一次。开发时可以用 `MILO_LARK_CLI` 指定路径，或直接使用 PATH 里已有的 `lark-cli`。
- **应用**：本机终端（`~/.lark-cli`，或启动后端时的 `LARKSUITE_CLI_CONFIG_DIR`）已经注册过飞书应用就直接复用，只复制它的 `config.json`；终端已登录时点“连接”即连上。本机也没有时，Milo 在后台运行 `lark-cli config init --new`，弹窗里显示注册二维码，在浏览器创建一个你自己的应用后自动进入扫码授权。自行打包或部署时，也可以在启动后端的环境里设置 `MILO_FEISHU_APP_ID` / `MILO_FEISHU_APP_SECRET` 使用固定的应用，用户只需扫码授权。代码仓库里不包含任何应用凭据。
- **凭据**：应用密钥和用户 token 由 `lark-cli` 存放在系统钥匙串（macOS 为 `~/Library/Application Support/lark-cli/`），按“应用 ID + 用户”区分；Milo 只调用 `lark-cli`，不保存凭据。连接配置在 `<数据目录>/connectors/feishu/`，任务里的 Claude/Codex 调用 `lark-cli` 时也使用这份配置。
- **授权卡片**：任务里飞书报未登录或缺权限时，Agent 会在任务文档里请求授权，对话里出现飞书授权卡片；扫码授权后任务自动继续。应用没有开通所需权限时，卡片会给出开通链接，也可以跳过，让 Agent 用现有权限换个方式完成。
- **解绑**：“解绑”退出 Milo 里的飞书账号，重新连接只需再扫码一次。和终端共用同一个应用时，解绑只移除 Milo 这份配置，不会退出终端和其他 Agent 的登录。

`-project .` 指定项目上下文目录，不是安全沙箱。任务还可选择已登记的工作目录。**重启必须使用同一个 `-data` 路径才能读取原有记录**；换项目建议用独立数据目录。同一数据目录同时只能运行一个后端，第二个会直接报错退出。两个终端分别按 `Ctrl+C` 停止，不会删除数据；后端在退出前会先停止正在执行的任务（结束其 Agent 进程并记录为已停止）。有任务在执行时 `SIGTERM` 会被忽略，需先停止任务或使用 `Ctrl+C`。

## 完成第一个任务

1. 点击 **新任务**，选择可用运行器和工作目录；按需从 Flow 库选择参考模板，不选也能开始。
2. 输入目标、已有材料和授权范围。问答和一句话就能验收的小改动会直接完成；需要拆解的交付，Agent 先只读调查，按**用户能验收的成果**提出计划（每个成果带预期成果和验收标准），不会马上动手。
3. 在对话或右侧 **成果与交付** 面板确认计划（“确认并开始”），或直接回复修改意见。确认后 Milo 逐个成果执行，每个成果单独一轮，面板实时显示正在做哪个成果。执行中可以继续发消息，消息会排队，在当前成果结束后处理。
4. 处理真正阻塞的问题或工具审批。审批卡只针对运行器实际提出的这一次工具请求，选项只有“仅允许这次 / 拒绝”，不写入会话级或长期授权规则；Claude 与 Codex 一致。是否弹出审批由任务的权限模式决定（请求批准 / 帮我批准 / 完全访问权限）。
5. 检查每个成果的结果：**你得到了什么 / 需要你 / 限制**，技术细节默认折叠；产出（文件版本、链接、预览地址）和 Milo 从 git 观察到的代码变更挂在对应成果下。成果完成后执行 **交付检查**（单测、评审、合并、自测等），需要授权或由你确认的检查会停下来等你。
6. 全部交付后可以 **沉淀为 Flow**，把这次的成果拆分（每个成果一个环节，连同交付的产出和先后关系）保存为 Flow，下次同类需求直接引用。

每条用户消息对应一次运行器调用，后续消息在同一运行器会话中 resume；Milo 调度的每个成果也是同一会话中的一轮。正常回合结束后任务可能显示暂停，是否完成看成果、交付检查和面板顶部的状态。可用停止按钮取消当前调用，拒权后不得绕过执行。Flow 只是推荐的环节与顺序，不授予执行权限、也不自行调度，详见 [技术设计](architecture.md)。

## 设置与安全边界

- 设置提供运行器检查、模型连接及提示词管理。原生连接沿用后端子进程能看到的 CLI 环境；在另一个终端设置密钥不会自动改变已运行的后端。
- 自定义连接按运行器保存在数据目录，用于后续 CLI 调用。密钥不是系统钥匙串加密存储，请保护数据目录，不提交密钥、配置备份或敏感日志。
- 所有接口只接受本机同源访问：Host 必须是回环地址（防 DNS 重绑定），浏览器请求的 Origin 必须与页面同源，localhost 上其他端口的页面也不能调用。这不等于登录认证或多租户隔离；不要把本地 API 暴露到公网。
- Agent 以启动后端的系统账号运行，工作目录不是 OS 沙箱。执行前确认工具、技能、文件和外部服务的信任边界。
- 开发方式是浏览器应用；需要原生窗口时见 [macOS 桌面客户端](desktop-macos.md)、[Windows 客户端](desktop-windows.md)。
