# 构建 Milo Windows 测试客户端：Tauri 原生窗口 + 内嵌前端的 Go 服务 sidecar，输出 NSIS 安装包。
# 必须在 Windows 上运行，需要 Go、Node.js 和 Rust（rustup，MSVC 工具链）在 PATH 里。
# 版本号以 desktop/src-tauri/tauri.conf.json 为准。
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts/package-windows.ps1 [-Arch x64|arm64] [-SkipFrontend]
# 可选环境变量（与 package-mac.sh 相同）：
#   MILO_OUT_DIR           输出目录，默认 build/
#   MILO_SERVER_URL        内置的推理服务入口，界面不显示也不能改；不设时默认官方 Milo Cloud（https://service.amilo.top）
#   MILO_UPDATE_URL / MILO_UPDATER_PUBKEY / TAURI_SIGNING_PRIVATE_KEY(_PATH) / MILO_RELEASE_NOTES
#                          自动更新，含义同 package-mac.sh；客户端先读 <目录>/latest.json，再读 <目录>/windows-<arch>.json
#   MILO_WIN_SIGN_COMMAND  代码签名命令，%1 代表待签文件；设置后主程序、sidecar 和安装包都会签名，
#                          用户安装时不再出现“Windows 已保护你的电脑”。例如 Azure Trusted Signing：
#                          trusted-signing-cli -e https://xxx.codesigning.azure.net -a <账号> -c <证书配置> %1
#                          或 signtool：signtool sign /fd sha256 /tr http://timestamp.digicert.com /td sha256 /a %1
# 飞书应用的 App ID / App Secret 是用户自己的本地数据，不打进安装包。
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
    if ($env:MILO_SERVER_URL) {
        $ldflags += " -X $pkg.builtinServerURL=$($env:MILO_SERVER_URL)"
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
    $tauriConfig = @()
    $overrides = @{}
    if ($env:MILO_WIN_SIGN_COMMAND) {
        $overrides.bundle = @{ windows = @{ signCommand = $env:MILO_WIN_SIGN_COMMAND } }
    } else {
        Write-Warning "未设置 MILO_WIN_SIGN_COMMAND，安装包未签名，用户首次运行会看到 SmartScreen 拦截"
    }
    $updateUrl = if ($env:MILO_UPDATE_URL) { $env:MILO_UPDATE_URL.TrimEnd("/") } else { "" }
    if ($updateUrl -or $env:MILO_UPDATER_PUBKEY) {
        if (-not $updateUrl.StartsWith("https://") -or -not $env:MILO_UPDATER_PUBKEY) {
            throw "自动更新需要同时设置 https 的 MILO_UPDATE_URL 和 MILO_UPDATER_PUBKEY"
        }
        if (-not ($env:TAURI_SIGNING_PRIVATE_KEY -or $env:TAURI_SIGNING_PRIVATE_KEY_PATH)) {
            throw "自动更新需要签名私钥：设置 TAURI_SIGNING_PRIVATE_KEY 或 TAURI_SIGNING_PRIVATE_KEY_PATH"
        }
        $overrides.plugins = @{ updater = @{
            # 先读四个平台合一的 latest.json；读不到再读分平台文件（0.2.0 只认分平台文件）
            endpoints = @("$updateUrl/latest.json", "$updateUrl/{{target}}-{{arch}}.json")
            pubkey = $env:MILO_UPDATER_PUBKEY
            requireSignedVersion = $true
            windows = @{ installMode = "passive" }
        } }
    } else {
        Write-Warning "未设置 MILO_UPDATE_URL，这个包没有自动更新，用户只能手动下载新版本"
    }
    if ($overrides.Count -gt 0) {
        # 配置写进临时文件再传路径：PowerShell 把带引号的 JSON 传给 npx 时会吃掉引号。
        # 用 WriteAllText 写无 BOM 的 UTF-8，Windows PowerShell 的 Set-Content 会带 BOM，JSON 解析不认。
        $configFile = Join-Path ([System.IO.Path]::GetTempPath()) "milo-build-config.json"
        $overrides | ConvertTo-Json -Depth 6 | ForEach-Object { [System.IO.File]::WriteAllText($configFile, $_) }
        $tauriConfig = @("--config", $configFile)
    }
    Push-Location desktop
    try {
        npx tauri build --target $triple @tauriConfig
        if ($LASTEXITCODE -ne 0) { throw "tauri build 失败" }
    } finally {
        Pop-Location
    }

    $bundle = Join-Path $root "desktop/src-tauri/target/$triple/release/bundle/nsis"
    $installer = Get-ChildItem $bundle -Filter "*-setup.exe" | Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not $installer) { throw "没有找到 NSIS 安装包：$bundle" }
    $target = Join-Path $outDir "Milo-$version-windows-$Arch-setup.exe"
    Copy-Item $installer.FullName $target -Force

    if ($updateUrl) {
        # Windows 的更新包就是安装包本身，客户端下载后以 passive 模式静默覆盖安装。
        Write-Host "==> 生成更新包"
        $updateDir = Join-Path $outDir "update"
        New-Item -ItemType Directory -Force $updateDir | Out-Null
        $archive = "Milo-$version-windows-$Arch-setup.exe"
        Copy-Item $target (Join-Path $updateDir $archive) -Force
        Push-Location desktop
        try {
            npx tauri signer sign --app-version $version (Join-Path $updateDir $archive)
            if ($LASTEXITCODE -ne 0) { throw "更新包签名失败" }
        } finally {
            Pop-Location
        }
        $signatureFile = Join-Path $updateDir "$archive.sig"
        $updaterArch = if ($Arch -eq "arm64") { "aarch64" } else { "x86_64" }
        [ordered]@{
            version = $version
            notes = if ($env:MILO_RELEASE_NOTES) { $env:MILO_RELEASE_NOTES } else { "" }
            pub_date = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
            url = "$updateUrl/$archive"
            signature = (Get-Content -Raw $signatureFile).Trim()
        } | ConvertTo-Json | ForEach-Object { [System.IO.File]::WriteAllText((Join-Path $updateDir "windows-$updaterArch.json"), $_) }
        Remove-Item $signatureFile
        Write-Host "更新文件: $updateDir（上传到 $updateUrl/ 即发布）"
    }

    @"
Milo 本地测试客户端 $version ($revision)

1. 双击 Milo-$version-windows-$Arch-setup.exe 安装（装在当前用户下，不需要管理员权限，一路“下一步”即可，
   装完自动打开 Milo，开始菜单和桌面都有快捷方式）。
   若弹出蓝色的“Windows 已保护你的电脑”：点左侧小字“更多信息”，再点出现的“仍要运行”。只需一次。
   若浏览器提示“不常下载”：在下载列表里点“…”→“保留”→“仍然保留”。
   它是独立窗口应用，本地服务随应用一起启动和退出，关闭窗口即退出。
2. 必须先自行安装并登录一个 Agent 运行器，否则任务无法执行：
   Claude Code: https://code.claude.com/docs/en/setup  之后运行 claude auth login
   或 Codex CLI，安装后完成登录。Claude Code 在 Windows 上还需要 Git for Windows。
3. 连接飞书：在“插件 > 连接器”里点飞书 →“安装并连接”，会从飞书官方下载命令行工具（只需一次），
   然后用飞书扫码授权自己的账号。
4. 数据与日志目录：%USERPROFILE%\.milo（可在 设置 → 通用 → 数据目录 里更换，重新打开 Milo 后生效）
   反馈问题时请附上该目录下的 client.log。
"@ | Set-Content -Encoding UTF8 (Join-Path $outDir "先读我-Windows.txt")

    Write-Host ""
    Write-Host "完成: $target"
    (Get-FileHash $target -Algorithm SHA256).Hash.ToLower()
} finally {
    Pop-Location
}
