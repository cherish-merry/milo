# 构建 Milo Windows 测试客户端：Tauri 原生窗口 + 内嵌前端的 Go 服务 sidecar，输出 NSIS 安装包。
# 必须在 Windows 上运行，需要 Go、Node.js 和 Rust（rustup，MSVC 工具链）在 PATH 里。
# 版本号以 desktop/src-tauri/tauri.conf.json 为准。
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts/package-windows.ps1 [-Arch x64|arm64] [-SkipFrontend]
# 可选环境变量（与 package-mac.sh 相同）：
#   MILO_OUT_DIR           输出目录，默认 build/
#   MILO_FEISHU_APP_ID / MILO_FEISHU_APP_SECRET
#                          可选：内置你自己的飞书应用，用户只需扫码授权；凭据不进代码仓库
#   MILO_FLOWHUB_URL       内置 FlowHub 地址；不设置时用户需先在设置里填写
#   MILO_SERVER_URL        内置团队 Milo 服务地址；设置后需要先登录
[CmdletBinding()]
param(
    [ValidateSet("x64", "arm64")]
    [string]$Arch = "x64",
    [switch]$SkipFrontend
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    if ($env:OS -ne "Windows_NT") { throw "只能在 Windows 上打包安装包" }
    foreach ($tool in "go", "node", "npm", "cargo") {
        if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) {
            throw "缺少 $tool；Rust 工具链用 https://rustup.rs 安装（选择 MSVC）"
        }
    }

    $version = node -p "require('./desktop/src-tauri/tauri.conf.json').version"
    $revision = git rev-parse --short HEAD 2>$null
    if (-not $revision) { $revision = "unknown" }
    # 已跟踪文件有未提交改动（含暂存）时标记 -dirty，测试包能看出是否来自干净的提交。
    if ($revision -ne "unknown") {
        git diff --quiet HEAD -- 2>$null
        if ($LASTEXITCODE -ne 0) { $revision = "$revision-dirty" }
    }
    $outDir = if ($env:MILO_OUT_DIR) { $env:MILO_OUT_DIR } else { Join-Path $root "build" }
    $goArch, $triple = if ($Arch -eq "arm64") { "arm64", "aarch64-pc-windows-msvc" } else { "amd64", "x86_64-pc-windows-msvc" }

    if (-not $SkipFrontend) {
        if (-not (Test-Path "web/node_modules")) {
            npm --prefix web ci
            if ($LASTEXITCODE -ne 0) { throw "npm ci 失败" }
        }
        npm --prefix web run build
        if ($LASTEXITCODE -ne 0) { throw "前端构建失败" }
    }
    if (-not (Test-Path "web/dist/index.html")) { throw "缺少 web/dist/index.html，先运行 npm --prefix web run build" }

    Write-Host "==> 嵌入前端资源"
    if (Test-Path "internal/webui/dist") { Remove-Item "internal/webui/dist" -Recurse -Force }
    Copy-Item "web/dist" "internal/webui/dist" -Recurse

    Write-Host "==> 构建后端 sidecar ($version-$revision, $triple)"
    $binaries = Join-Path $root "desktop/src-tauri/binaries"
    New-Item -ItemType Directory -Force -Path $binaries, $outDir | Out-Null
    # 构建标识写进 sidecar，client.log 每次启动的标题行会带上它。
    $pkg = "github.com/milo-dev/milo/internal/server"
    $ldflags = "-s -w -X main.buildVersion=$version-$revision"
    if ($env:MILO_FEISHU_APP_ID -and $env:MILO_FEISHU_APP_SECRET) {
        $ldflags += " -X $pkg.builtinFeishuAppID=$($env:MILO_FEISHU_APP_ID) -X $pkg.builtinFeishuAppSecret=$($env:MILO_FEISHU_APP_SECRET)"
    }
    if ($env:MILO_FLOWHUB_URL) {
        $ldflags += " -X $pkg.builtinFlowHubURL=$($env:MILO_FLOWHUB_URL)"
    } else {
        Write-Warning "未设置 MILO_FLOWHUB_URL，用户需先在设置里填写 FlowHub 地址才能安装 FlowHub 技能"
    }
    if ($env:MILO_SERVER_URL) {
        $ldflags += " -X $pkg.builtinServerURL=$($env:MILO_SERVER_URL)"
    } else {
        Write-Host "提示：未设置 MILO_SERVER_URL，客户端不需要登录，推理服务由用户在设置里自行连接"
    }
    # sidecar 保持控制台子系统：Tauri 以无窗口方式启动它，它派生的 claude/codex/git 继承这个隐藏的控制台，
    # 不会各自弹出黑色窗口。
    $env:CGO_ENABLED = "0"; $env:GOOS = "windows"; $env:GOARCH = $goArch
    try {
        go build -tags miloui -trimpath -ldflags $ldflags -o (Join-Path $binaries "milo-server-$triple.exe") ./cmd/milo
        if ($LASTEXITCODE -ne 0) { throw "go build 失败" }
    } finally {
        Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    }

    Write-Host "==> 构建 Tauri 客户端"
    if (-not (Test-Path "desktop/node_modules")) {
        npm --prefix desktop ci
        if ($LASTEXITCODE -ne 0) { throw "npm ci (desktop) 失败" }
    }
    rustup target add $triple | Out-Null
    Push-Location desktop
    try {
        npx tauri build --target $triple
        if ($LASTEXITCODE -ne 0) { throw "tauri build 失败" }
    } finally {
        Pop-Location
    }

    $bundle = Join-Path $root "desktop/src-tauri/target/$triple/release/bundle/nsis"
    $installer = Get-ChildItem $bundle -Filter "*-setup.exe" | Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not $installer) { throw "没有找到 NSIS 安装包：$bundle" }
    $target = Join-Path $outDir "Milo-$version-$Arch-setup.exe"
    Copy-Item $installer.FullName $target -Force

    @"
Milo 本地测试客户端 $version ($revision)

1. 双击 Milo-$version-$Arch-setup.exe 安装（装在当前用户下，不需要管理员权限）。
   首次打开若提示“Windows 已保护你的电脑”，点“更多信息”→“仍要运行”。
   它是独立窗口应用，本地服务随应用一起启动和退出，关闭窗口即退出。
2. 必须先自行安装并登录一个 Agent 运行器，否则任务无法执行：
   Claude Code: https://code.claude.com/docs/en/setup  之后运行 claude auth login
   或 Codex CLI，安装后完成登录。Claude Code 在 Windows 上还需要 Git for Windows。
3. 连接飞书：在“插件 > 连接器”里点飞书 →“安装并连接”，会从飞书官方下载命令行工具（只需一次），
   然后用飞书扫码授权自己的账号。
4. 数据与日志目录：%LOCALAPPDATA%\app.milo.client
   反馈问题时请附上该目录下的 client.log。
"@ | Set-Content -Encoding UTF8 (Join-Path $outDir "先读我-Windows.txt")

    Write-Host ""
    Write-Host "完成: $target"
    (Get-FileHash $target -Algorithm SHA256).Hash.ToLower()
} finally {
    Pop-Location
}
