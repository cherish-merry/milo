#!/bin/bash
# 构建 Milo macOS 测试客户端：Tauri 原生窗口 + 内嵌前端的 Go 服务 sidecar，输出 dmg。
# 版本号以 desktop/src-tauri/tauri.conf.json 为准。
# 可选环境变量：
#   SKIP_FRONTEND=1        跳过 npm 构建，复用现有 web/dist
#   MILO_SIGN_IDENTITY   Developer ID 签名身份，缺省使用 ad-hoc 签名
#   MILO_NOTARY_PROFILE  notarytool 钥匙串配置名，设置后提交公证并装订
#   MILO_OUT_DIR         输出目录，默认 build/
#   MILO_FEISHU_APP_ID / MILO_FEISHU_APP_SECRET
#                          可选：内置你自己的飞书应用，用户只需扫码授权；不设置时复用本机应用或引导用户注册。凭据不进代码仓库
#   MILO_FLOWHUB_URL     内置 FlowHub 地址，FlowHub 上的 Flow 和技能从这里安装；
#                          不设置时用户需先在设置里填写 FlowHub 地址
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "只能在 macOS 上打包 dmg" >&2
  exit 1
fi
export PATH="$HOME/.cargo/bin:$PATH"
if ! command -v cargo >/dev/null; then
  echo "缺少 Rust 工具链，先安装：curl https://sh.rustup.rs -sSf | sh" >&2
  exit 1
fi

version="$(node -p "require('./desktop/src-tauri/tauri.conf.json').version")"
revision="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
# 已跟踪文件有未提交改动（含暂存）时标记 -dirty，测试包能看出是否来自干净的提交。
if [[ "$revision" != unknown ]] && ! git diff --quiet HEAD -- 2>/dev/null; then
  revision="$revision-dirty"
fi
identity="${MILO_SIGN_IDENTITY:--}"
out_dir="${MILO_OUT_DIR:-$root/build}"
stage="$out_dir/dmg-root"
bundle="$root/desktop/src-tauri/target/universal-apple-darwin/release/bundle/macos/Milo.app"
app="$stage/Milo.app"
dmg="$out_dir/Milo-$version.dmg"

if [[ "${SKIP_FRONTEND:-0}" != "1" ]]; then
  npm --prefix web run build
fi
if [[ ! -f web/dist/index.html ]]; then
  echo "缺少 web/dist/index.html，先运行 npm --prefix web run build" >&2
  exit 1
fi

echo "==> 嵌入前端资源"
rm -rf internal/webui/dist "$stage" "$dmg"
cp -R web/dist internal/webui/dist

echo "==> 构建后端 sidecar ($version-$revision)"
binaries="$root/desktop/src-tauri/binaries"
mkdir -p "$binaries" "$out_dir"
# 构建标识写进 sidecar，client.log 每次启动的标题行会带上它。
ldflags="-s -w -X main.buildVersion=$version-$revision"
pkg="github.com/milo-dev/milo/internal/server"
if [[ -n "${MILO_FEISHU_APP_ID:-}" && -n "${MILO_FEISHU_APP_SECRET:-}" ]]; then
  ldflags+=" -X $pkg.builtinFeishuAppID=$MILO_FEISHU_APP_ID -X $pkg.builtinFeishuAppSecret=$MILO_FEISHU_APP_SECRET"
fi
if [[ -n "${MILO_FLOWHUB_URL:-}" ]]; then
  ldflags+=" -X $pkg.builtinFlowHubURL=$MILO_FLOWHUB_URL"
else
  echo "警告：未设置 MILO_FLOWHUB_URL，用户需先在设置里填写 FlowHub 地址才能安装 FlowHub 技能" >&2
fi
if [[ -n "${MILO_SERVER_URL:-}" ]]; then
  ldflags+=" -X $pkg.builtinServerURL=$MILO_SERVER_URL"
else
  echo "提示：未设置 MILO_SERVER_URL，客户端不需要登录，推理服务由用户在设置里自行连接" >&2
fi
for pair in arm64:aarch64 amd64:x86_64; do
  CGO_ENABLED=0 GOOS=darwin GOARCH="${pair%%:*}" go build -tags miloui -trimpath \
    -ldflags "$ldflags" -o "$binaries/milo-server-${pair##*:}-apple-darwin" ./cmd/milo
done
# Tauri 分架构编译后再合并，三个文件都需要存在。
lipo -create -output "$binaries/milo-server-universal-apple-darwin" \
  "$binaries/milo-server-aarch64-apple-darwin" "$binaries/milo-server-x86_64-apple-darwin"

echo "==> 构建 Tauri 客户端"
[[ -d desktop/node_modules ]] || npm --prefix desktop install
(cd desktop && npx tauri build --target universal-apple-darwin)

echo "==> 组装 dmg 内容"
mkdir -p "$stage"
cp -R "$bundle" "$app"
cat > "$stage/先读我.txt" <<TXT
Milo 本地测试客户端 $version ($revision)

1. 把 Milo.app 拖进"应用程序"文件夹，然后双击启动。
   它是独立窗口应用，本地服务随应用一起启动和退出，用 Cmd+Q 正常退出。
2. 首次打开若提示"无法验证开发者"，在"系统设置 > 隐私与安全性"里点"仍要打开"，
   或在终端执行：xattr -dr com.apple.quarantine /Applications/Milo.app
3. 必须先自行安装并登录一个 Agent 运行器，否则任务无法执行：
   Claude Code: https://code.claude.com/docs/en/setup  之后运行 claude auth login
   或 Codex CLI，安装后完成登录。
4. 连接飞书：在"插件 > 连接器"里点飞书 →"安装并连接"，会从飞书官方下载命令行工具（只需一次），
   然后用飞书扫码授权自己的账号。技能可以在"插件 > 技能 > FlowHub"里直接安装。
5. 数据与日志目录：~/Library/Application Support/Milo
   反馈问题时请附上该目录下的 client.log。
TXT
ln -s /Applications "$stage/Applications"

echo "==> 签名 (identity: $identity)"
if [[ "$identity" == "-" ]]; then
  codesign --force --sign - "$app/Contents/MacOS/milo-server"
  codesign --force --sign - "$app"
else
  codesign --force --options runtime --timestamp --sign "$identity" "$app/Contents/MacOS/milo-server"
  codesign --force --options runtime --timestamp --sign "$identity" "$app"
fi
codesign --verify --strict "$app"

echo "==> 打包 dmg"
hdiutil create -volname "Milo $version" -srcfolder "$stage" -ov -format UDZO -quiet "$dmg"

if [[ "$identity" != "-" ]]; then
  codesign --force --sign "$identity" --timestamp "$dmg"
  if [[ -n "${MILO_NOTARY_PROFILE:-}" ]]; then
    echo "==> 提交公证"
    xcrun notarytool submit "$dmg" --keychain-profile "$MILO_NOTARY_PROFILE" --wait
    xcrun stapler staple "$dmg"
  fi
fi

echo
echo "完成: $dmg"
shasum -a 256 "$dmg"
