# 远程执行（远程推理 + 本地执行）

Milo 可以运行在服务器上：任务调度、Agent 推理循环和模型凭据都在服务端，读写文件、执行命令和 git 发生在用户自己的电脑上。用户电脑上运行 `milo agentd`，主动连到服务端，不需要开放端口。

执行位置**按任务选择**：输入框底部的「执行位置」列出「本机」（运行 Milo 的这台电脑）和已连接的设备，任务创建后固定。服务没有用 `-remote` 启动时不显示这个选择，界面与原来一致。两种位置是**同一套逻辑**，区别只在任务用哪个执行器和哪套工具：

| | 本机 | 设备 |
| --- | --- | --- |
| 访问工作目录 | `executor.Local` 直接操作本机 | `executor.Remote` 转给设备上的 agentd，由那边的 `executor.Local` 执行 |
| Agent 的文件/命令工具 | CLI 自带的 Read/Edit/Bash 等 | CLI 只保留 `Skill,Agent`，经 MCP 使用 Milo 工具桥的 Read/Write/Edit/Bash/Glob/Grep |
| 设备连接 | 无 | agentd 用 `MILO_AGENT_TOKEN` 连接 `/api/agent/connect` |

任务文档读写、git 变更观察、产出归档、聊天附件、工作目录校验都只通过 `executor.Executor` 访问工作目录，任务代码里没有 `if remote` 分支。

## 快速试用（一台机器）

```bash
make build
export MILO_AGENT_TOKEN=$(openssl rand -hex 24)

# 终端一：远程模式的服务端
./milo serve -remote -data /tmp/milo-server -port 9800

# 终端二：设备端（-root 是允许服务端访问的目录，可重复；默认是 home 目录）
./milo agentd -server http://127.0.0.1:9800 -device my-mac -root "$HOME/code"

# 终端三：界面
MILO_API_TARGET=http://127.0.0.1:9800 npm --prefix web run dev -- --port 1422
```

打开界面后在「执行位置」里选择 `my-mac` 再发消息。`GET /api/agent/devices` 返回在线设备。选了设备、没选工作目录的任务会在设备的 `-data`（默认 `~/.milo-agent`）下新建 `tasks/<task-id>/`；选择工作目录时，列表只显示该设备上的目录，原生目录选择器在设备上弹出，路径是设备上的路径。服务部署在别人的机器上时加 `-remote-only`，界面不再提供「本机」。

创建任务的接口 `POST /api/tasks` 用 `device` 指定执行位置（省略为本机）；`GET /api/workspaces?device=`、`POST /api/workspaces`、`POST /api/workspaces/pick` 同样带 `device`。设备离线、所选工作空间不在该设备上、在设备上选择 Codex 时，创建请求直接返回 400。

想在不起 agentd 的情况下验证工具桥这条路径，可以在本地模式加 `-proxy-tools`：本机任务也改用工具桥，CLI 的会话目录变为 `<data>/tasks/<id>/agent-host`。已有任务切换这个开关后，旧会话在新目录下找不到，会按“会话不存在”新建会话。

## 组成

- `internal/executor`：`Executor` 接口、`Local`（唯一的执行实现）、`Remote`（只做传输）、`Hub`（服务端设备注册）、`Agent`（设备端连接与重连）。协议是 HTTP 升级（`Upgrade: milo-agent/1`）后的双向 JSON 消息流，服务端发请求，agentd 回结果，`$cancel` 取消进行中的调用。
- `internal/toolbridge`：把执行器包装成 MCP 工具，挂在 `/api/mcp/{token}`。令牌每轮生成、轮次结束作废，端点只在服务端本机回环可访问。
- `internal/runner`：`AgentRequest.Tools` 非空时，Claude 以 `--tools Skill,Agent --mcp-config ...` 启动，工作目录是服务端的 `agent-host`；工具名 `mcp__milo__Bash` 在事件和审批卡上显示为 `Bash`。
- `cmd/milo`：`serve -remote [-agent-listen ADDR] [-remote-only]`、`serve -proxy-tools`、`agentd`。
- 界面：`web/src/task/LocationPicker.tsx`（执行位置）；工作空间选择器按执行位置列目录；侧栏分组带设备名。

## 行为与边界

- **不重放**：连接断开时进行中的调用立即以“设备不在线”失败，不迁移到新连接，不自动重试（命令不幂等）。设备离线时任务详情照常可读，新消息直接返回“设备不在线”。agentd 断线后按 1s→30s 退避重连；服务端每 20 秒心跳一次。
- **权限**：Read/Glob/Grep 预先放行，但只能访问任务工作目录；Write/Edit/Bash 照常由权限模式决定，需要确认时出现与本地相同的一次性审批卡。agentd 另外把所有路径限制在 `-root` 和 `-data` 之内（先解析符号链接）；`Bash` 能做的事不受目录限制，这一点与本地模式相同。
- **Bash 语义**：每次调用都是新的 shell，从任务工作目录开始，`cd` 和环境变量不保留；不支持交互输入和后台运行。默认超时 2 分钟，最长 10 分钟。
- **锁**：任务文档的读改写锁在服务端按“设备 + 路径”互斥，不跨网络持有文件锁。
- **只支持 Claude Code**：Codex 的命令和改文件能力内置在 CLI 里，无法整体换成转发工具，远程模式下会直接报错，不启动进程。

## 尚未覆盖

- **认证与多租户**：界面和 API 仍只接受本机回环的同源请求，设备只有一个共享令牌。公网部署需要用户登录、按设备签发和吊销令牌、每个任务的运行器放进独立沙箱。`-agent-listen` 只额外开放设备连接入口。
- **服务端的 CLI 环境**：Skill 读取的是服务端的技能目录；技能里的 `` !`command` `` 动态命令、用户或项目设置里的 hooks 会在服务端执行。上云前要把服务端 CLI 的设置和技能管起来。
- **飞书连接器、自动化前置检查脚本**：仍在服务端执行。
- **自动化**：自动化表单没有执行位置选择；选了设备上的工作目录时在该设备上执行，否则在本机执行。
- **任务文档观察**：远程模式下仍按 100ms 轮询读取，可以改为设备端监听文件后推送。
