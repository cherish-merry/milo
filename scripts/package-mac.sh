#!/bin/bash
# 构建 Milo macOS 测试客户端：Tauri 原生窗口 + 内嵌前端的 Go 服务 sidecar，输出 dmg。
# 版本号以 desktop/src-tauri/tauri.conf.json 为准。
# 可选环境变量：
#   SKIP_FRONTEND=1        跳过 npm 构建，复用现有 web/dist
#   MILO_SIGN_IDENTITY   Developer ID 签名身份，缺省使用 ad-hoc 签名
#   MILO_NOTARY_PROFILE  notarytool 钥匙串配置名，设置后提交公证并装订
#   MILO_OUT_DIR         输出目录，默认 build/
#   MILO_SERVER_URL      默认的团队推理服务地址，用户连接推理服务时预先填好；是否需要登录由服务端决定
#   自动更新（三项都设置才启用，否则打出的包没有自动更新）：
#   MILO_UPDATE_URL      更新文件的托管目录（https），客户端从 <目录>/darwin-<arch>.json 查询新版本，
#                          把 build/update/ 下的文件原样上传到这个目录即可发布
#   MILO_UPDATER_PUBKEY  更新签名公钥（npx --prefix desktop tauri signer generate 生成的 .pub 内容）
#   TAURI_SIGNING_PRIVATE_KEY(_PATH)  对应的私钥（内容或路径），有密码时再设 TAURI_SIGNING_PRIVATE_KEY_PASSWORD
#   MILO_RELEASE_NOTES   可选，更新说明，显示在客户端的“有新版本”提示里
# 飞书应用的 App ID / App Secret 是用户自己的本地数据，不打进安装包。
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
if [[ -n "${MILO_SERVER_URL:-}" ]]; then
  ldflags+=" -X $pkg.builtinServerURL=$MILO_SERVER_URL"
fi
for pair in arm64:aarch64 amd64:x86_64; do
  CGO_ENABLED=0 GOOS=darwin GOARCH="${pair%%:*}" go build -tags miloui -trimpath \
    -ldflags "$ldflags" -o "$binaries/milo-server-${pair##*:}-apple-darwin" ./cmd/milo
done
# Tauri 分架构编译后再合并，三个文件都需要存在。
lipo -create -output "$binaries/milo-server-universal-apple-darwin" \
  "$binaries/milo-server-aarch64-apple-darwin" "$binaries/milo-server-x86_64-apple-darwin"

tauri_config=()
update_url="${MILO_UPDATE_URL%/}"
if [[ -n "$update_url" || -n "${MILO_UPDATER_PUBKEY:-}" ]]; then
  if [[ "$update_url" != https://* || -z "${MILO_UPDATER_PUBKEY:-}" ]]; then
    echo "自动更新需要同时设置 https 的 MILO_UPDATE_URL 和 MILO_UPDATER_PUBKEY" >&2
    exit 1
  fi
  if [[ -z "${TAURI_SIGNING_PRIVATE_KEY:-}${TAURI_SIGNING_PRIVATE_KEY_PATH:-}" ]]; then
    echo "自动更新需要签名私钥：设置 TAURI_SIGNING_PRIVATE_KEY 或 TAURI_SIGNING_PRIVATE_KEY_PATH" >&2
    exit 1
  fi
  tauri_config=(--config "$(UPDATE_URL="$update_url" node -e '
    console.log(JSON.stringify({ plugins: { updater: {
      endpoints: [process.env.UPDATE_URL + "/{{target}}-{{arch}}.json"],
      pubkey: process.env.MILO_UPDATER_PUBKEY,
      requireSignedVersion: true,
    } } }))')")
else
  echo "警告：未设置 MILO_UPDATE_URL，这个包没有自动更新，用户只能手动下载新版本" >&2
fi

echo "==> 构建 Tauri 客户端"
[[ -d desktop/node_modules ]] || npm --prefix desktop install
(cd desktop && npx tauri build --target universal-apple-darwin ${tauri_config[@]+"${tauri_config[@]}"})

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
   然后用飞书扫码授权自己的账号。
5. 数据与日志目录：~/.milo（可在 设置 → 通用 → 数据目录 里更换，重新打开 Milo 后生效）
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

if [[ -n "$update_url" ]]; then
  # 更新包用签名后的 .app 现打，不用 Tauri 在重新签名之前生成的那份；签名绑定版本号，
  # 旧版本的包不能被冒充成新版本推给用户。
  echo "==> 生成更新包"
  update_dir="$out_dir/update"
  archive="Milo-$version-universal.app.tar.gz"
  rm -rf "$update_dir" && mkdir -p "$update_dir"
  COPYFILE_DISABLE=1 tar -czf "$update_dir/$archive" -C "$stage" Milo.app
  (cd desktop && npx tauri signer sign --app-version "$version" "$update_dir/$archive")
  for arch in aarch64 x86_64; do
    ARCHIVE_URL="$update_url/$archive" SIGNATURE="$(cat "$update_dir/$archive.sig")" VERSION="$version" node -e '
      console.log(JSON.stringify({ version: process.env.VERSION, notes: process.env.MILO_RELEASE_NOTES || "",
        pub_date: new Date().toISOString(), url: process.env.ARCHIVE_URL, signature: process.env.SIGNATURE }, null, 2))' \
      > "$update_dir/darwin-$arch.json"
  done
  rm "$update_dir/$archive.sig"
  echo "更新文件: $update_dir（上传到 $update_url/ 即发布）"
fi

echo
echo "完成: $dmg"
shasum -a 256 "$dmg"
