# 在 Windows 上构建并启动 Milo：先构建前端并嵌入后端，再启动本地服务。
# 用法（需要 Go 1.26+ 和 Node.js 24.15+ 在 PATH 里）：
#   powershell -ExecutionPolicy Bypass -File scripts/run-windows.ps1 [-Port 8766] [-Data .milo-data] [-SkipWeb]
# -SkipWeb 复用已有的 web/dist 与 internal/webui/dist，只重新编译 Go 后端。
[CmdletBinding()]
param(
    [int]$Port = 8766,
    [string]$Data = ".milo-data",
    [switch]$SkipWeb
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    if (-not $SkipWeb) {
        if (-not (Test-Path "web/node_modules")) {
            npm --prefix web ci
            if ($LASTEXITCODE -ne 0) { throw "npm ci failed" }
        }
        npm --prefix web run build
        if ($LASTEXITCODE -ne 0) { throw "npm run build failed" }
        # 前端构建产物要放进被 go:embed 的目录，-tags miloui 的构建才会带上界面。
        if (Test-Path "internal/webui/dist") { Remove-Item "internal/webui/dist" -Recurse -Force }
        Copy-Item "web/dist" "internal/webui/dist" -Recurse
    }
    go build -tags miloui -o milo.exe ./cmd/milo
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }
    Write-Host "Milo backend listening on http://127.0.0.1:$Port (data: $Data)"
    & "$root/milo.exe" serve -data $Data -project $root -port $Port
} finally {
    Pop-Location
}
