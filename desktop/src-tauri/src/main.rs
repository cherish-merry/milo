#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Condvar, Mutex};
use std::time::Duration;

use tauri::webview::{DownloadEvent, NewWindowResponse};
use tauri::{
    AppHandle, Manager, RunEvent, Runtime, State, Url, Webview, WebviewUrl, WebviewWindowBuilder,
};
use tauri_plugin_shell::process::{CommandChild, CommandEvent, TerminatedPayload};
use tauri_plugin_shell::ShellExt;
use tauri_plugin_updater::UpdaterExt;

/// 退出时留给后端的收尾时间：它要先取消进行中的回合（结束其进程组并记录取消，
/// 后端自身最多等 10 秒），再关闭 HTTP 服务。必须比后端的等待上限长，否则提前
/// 强杀会让 Agent 子进程脱离后端继续运行。
const BACKEND_STOP_TIMEOUT: Duration = Duration::from_secs(12);

/// 交互式登录 shell 读环境的时限：用户的启动脚本可能加载版本管理器，
/// 超时就放弃补齐，不把窗口一直挡在加载页。
#[cfg(unix)]
const SHELL_ENVIRONMENT_TIMEOUT: Duration = Duration::from_secs(10);

/// 启动脚本自身的输出（欢迎语、版本管理器提示）排在标记之前，按标记切掉再解析。
#[cfg(unix)]
const ENVIRONMENT_MARKER: &str = "__milo_environment__";

/// 这些键描述取环境用的那个 shell 自身，不是用户配置。带给后端只会误导子进程，
/// 例如 TERM 会让 CLI 以为连着终端而在输出里混入 ANSI 颜色码。
#[cfg(unix)]
const SHELL_SESSION_KEYS: &[&str] = &[
    "_",
    "COLORTERM",
    "OLDPWD",
    "PWD",
    "SHLVL",
    "TERM",
    "TERM_PROGRAM",
    "TERM_PROGRAM_VERSION",
    "TERM_SESSION_ID",
    "TTY",
];

/// 用系统默认浏览器打开链接的命令。
#[cfg(target_os = "macos")]
fn opener(url: &str) -> Command {
    let mut command = Command::new("/usr/bin/open");
    command.arg(url);
    command
}

/// Windows 交给 url.dll 打开，不经过 cmd 的 start：后者会把链接里的 & 当成命令分隔符。
#[cfg(windows)]
fn opener(url: &str) -> Command {
    let mut command = Command::new("rundll32");
    command.args(["url.dll,FileProtocolHandler", url]);
    command
}

#[cfg(not(any(target_os = "macos", windows)))]
fn opener(url: &str) -> Command {
    let mut command = Command::new("xdg-open");
    command.arg(url);
    command
}

/// 后端异常退出后让使用者重新打开应用的说法：macOS 的窗口关掉后应用仍在，要用 Cmd+Q。
#[cfg(target_os = "macos")]
const RESTART_HINT: &str = "请按 Cmd+Q 退出后重新打开 Milo";
#[cfg(not(target_os = "macos"))]
const RESTART_HINT: &str = "请关闭窗口后重新打开 Milo";

/// 后端在系统浏览器里的 Google 登录完成后写出这一行（与 server.ActivateWindowLine 一致），外壳把窗口切到前台。
const ACTIVATE_LINE: &str = "Milo: bring the window to the front";

/// 后端启动后打印监听地址，窗口据此从加载页跳到真正的界面。
fn backend_url(line: &str) -> Option<String> {
    const PREFIX: &str = "http://127.0.0.1:";
    let start = line.find(PREFIX)? + PREFIX.len();
    let port: String = line[start..]
        .chars()
        .take_while(|candidate| candidate.is_ascii_digit())
        .collect();
    // 端口 0 表示对方实例还没公布地址，导航过去只会得到打不开的页面。
    match port.parse::<u16>() {
        Ok(port) if port > 0 => Some(format!("{PREFIX}{port}")),
        _ => None,
    }
}

/// 把后端最后一行输出安全地带进加载页的错误提示。
fn js_string(text: &str) -> String {
    let mut quoted = String::with_capacity(text.len() + 2);
    quoted.push('"');
    for character in text.chars() {
        match character {
            '"' => quoted.push_str("\\\""),
            '\\' => quoted.push_str("\\\\"),
            '\n' => quoted.push_str("\\n"),
            '\r' => {}
            '<' => quoted.push_str("\\u003c"),
            _ => quoted.push(character),
        }
    }
    quoted.push('"');
    quoted
}

/// 地址片段只保留未保留字符，其余按 UTF-8 百分号编码，加载页用 decodeURIComponent 还原。
fn fragment_text(text: &str) -> String {
    let mut encoded = String::with_capacity(text.len());
    for byte in text.bytes() {
        if byte.is_ascii_alphanumeric() || b"-_.~".contains(&byte) {
            encoded.push(byte as char);
        } else {
            encoded.push_str(&format!("%{byte:02X}"));
        }
    }
    encoded
}

/// 加载页在 Tauri 内置资源协议下的地址（与 tauri 内部 protocol::origin 的规则一致），
/// 仅在读不到窗口初始地址时使用。
fn bundled_loading_page() -> Url {
    let origin = if cfg!(windows) {
        "http://tauri.localhost"
    } else {
        "tauri://localhost"
    };
    Url::parse(&format!("{origin}/index.html")).expect("加载页地址无效")
}

/// 界面打开后后端退出时，加载页上显示的说明。
fn stopped_detail(ended: Option<&TerminatedPayload>, last_line: &str) -> String {
    let mut detail = match ended {
        Some(TerminatedPayload {
            signal: Some(signal),
            ..
        }) => format!("本地服务被信号 {signal} 结束。"),
        Some(TerminatedPayload {
            code: Some(code), ..
        }) => format!("本地服务已退出（退出码 {code}）。"),
        _ => "本地服务已退出。".to_string(),
    };
    if !last_line.is_empty() {
        detail.push_str("\n最后输出：");
        detail.push_str(last_line);
    }
    detail.push_str("\n\n");
    detail.push_str(RESTART_HINT);
    detail.push_str("；日志在数据目录下的 client.log。");
    detail
}

/// target=_blank 链接和 window.open 不在应用里开新窗口：http(s) 交给系统默认浏览器，
/// 其余协议一律不打开。
fn open_in_browser(url: &Url) {
    if !matches!(url.scheme(), "http" | "https") {
        return;
    }
    let url = url.to_string();
    std::thread::spawn(move || {
        let _ = opener(&url).status();
    });
}

/// 下载完成后在访达（Windows 上是资源管理器）中选中文件，让使用者知道它存到了哪里。
fn reveal_download(path: PathBuf) {
    #[cfg(target_os = "macos")]
    std::thread::spawn(move || {
        let _ = Command::new("/usr/bin/open").arg("-R").arg(path).status();
    });
    #[cfg(windows)]
    std::thread::spawn(move || {
        use std::os::windows::process::CommandExt;
        // explorer 不按常规规则解析参数，/select, 和带引号的路径必须原样拼成一个参数。
        let _ = Command::new("explorer")
            .raw_arg(format!("/select,\"{}\"", path.display()))
            .status();
    });
    #[cfg(not(any(target_os = "macos", windows)))]
    let _ = path;
}

/// 在 dir 下找一个未被占用的文件名：重名时在扩展名前追加 “ (n)”。
fn unused_path(dir: &Path, name: &str, taken: impl Fn(&Path) -> bool) -> PathBuf {
    let (stem, extension) = match name.rfind('.') {
        Some(dot) if dot > 0 => name.split_at(dot),
        _ => (name, ""),
    };
    let mut candidate = dir.join(name);
    let mut counter = 1;
    while taken(&candidate) {
        candidate = dir.join(format!("{stem} ({counter}){extension}"));
        counter += 1;
    }
    candidate
}

/// 下载（含 blob: 导出）统一存到“下载”文件夹。wry 只给出 WebKit 建议的文件名，
/// 这里只取其最后一段，避免写到别处；已存在的文件和进行中的下载都算占用，绝不覆盖。
fn save_download<R: Runtime>(
    webview: &Webview<R>,
    event: DownloadEvent<'_>,
    pending: &Mutex<Vec<(Url, PathBuf)>>,
) -> bool {
    match event {
        DownloadEvent::Requested { url, destination } => {
            let Ok(dir) = webview.path().download_dir() else {
                return false;
            };
            let name = destination
                .file_name()
                .map(|name| name.to_string_lossy().into_owned())
                .unwrap_or_else(|| "download".to_string());
            let mut pending = pending.lock().unwrap();
            let path = unused_path(&dir, &name, |candidate| {
                candidate.symlink_metadata().is_ok()
                    || pending.iter().any(|(_, reserved)| reserved == candidate)
            });
            *destination = path.clone();
            pending.push((url, path));
            true
        }
        DownloadEvent::Finished { url, success, .. } => {
            let mut pending = pending.lock().unwrap();
            if let Some(index) = pending.iter().position(|(requested, _)| *requested == url) {
                let (_, path) = pending.remove(index);
                if success {
                    reveal_download(path);
                }
            }
            true
        }
        _ => true,
    }
}

/// 用系统 kill 发 SIGINT，不为一个信号额外引入 libc 依赖。
#[cfg(unix)]
fn send_interrupt(pid: u32) -> bool {
    Command::new("/bin/kill")
        .arg("-INT")
        .arg(pid.to_string())
        .status()
        .is_ok_and(|status| status.success())
}

/// 结束后端及其派生的整棵进程树（Agent 运行器和它们的工具进程），只在优雅退出超时后使用。
/// taskkill 是控制台程序，不加 CREATE_NO_WINDOW 会在退出时闪出一个黑色窗口。
#[cfg(windows)]
fn kill_process_tree(pid: u32) {
    use std::os::windows::process::CommandExt;
    const CREATE_NO_WINDOW: u32 = 0x0800_0000;
    let _ = Command::new("taskkill")
        .args(["/F", "/T", "/PID", &pid.to_string()])
        .creation_flags(CREATE_NO_WINDOW)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .status();
}

/// 从登录交互 shell 读一份环境。读不到、超时或非 Unix 都返回空，照常启动后端。
#[cfg(unix)]
fn login_shell_environment() -> Vec<(String, String)> {
    let Ok(shell) = std::env::var("SHELL") else {
        return Vec::new();
    };
    let script = format!("printf %s {ENVIRONMENT_MARKER}; exec /usr/bin/env -0");
    let (sender, receiver) = std::sync::mpsc::channel();
    // 放在独立线程：启动脚本卡住时主线程仍按时继续拉起后端。
    std::thread::spawn(move || {
        let output = Command::new(shell)
            .args(["-ilc", &script])
            // 没有可读的 stdin，启动脚本里的交互提示会立刻结束而不是一直等输入。
            .stdin(Stdio::null())
            .stderr(Stdio::null())
            .output();
        let _ = sender.send(output);
    });
    match receiver.recv_timeout(SHELL_ENVIRONMENT_TIMEOUT) {
        Ok(Ok(output)) if output.status.success() => parse_environment(&output.stdout),
        _ => Vec::new(),
    }
}

#[cfg(not(unix))]
fn login_shell_environment() -> Vec<(String, String)> {
    Vec::new()
}

/// 解析 `env -0` 的输出：NUL 分隔的 KEY=VALUE，值里可以安全地带换行。
#[cfg(unix)]
fn parse_environment(stdout: &[u8]) -> Vec<(String, String)> {
    let text = String::from_utf8_lossy(stdout);
    let Some((_, body)) = text.split_once(ENVIRONMENT_MARKER) else {
        return Vec::new();
    };
    body.split('\0')
        .filter_map(|entry| entry.split_once('='))
        .filter(|(key, _)| {
            !key.is_empty()
                && !key.contains(|character: char| character.is_whitespace())
                && !SHELL_SESSION_KEYS.contains(key)
        })
        .map(|(key, value)| (key.to_owned(), value.to_owned()))
        .collect()
}

/// PATH 既不能照搬也不能跳过：用户装运行时的目录（Homebrew、版本管理器）只在 shell 的
/// PATH 里，系统目录只在本进程的 PATH 里，两边都要保留，按用户优先的顺序去重。
fn merged_path(shell_path: &str) -> String {
    let current = std::env::var("PATH").unwrap_or_default();
    let mut entries: Vec<&str> = Vec::new();
    for entry in shell_path.split(':').chain(current.split(':')) {
        if !entry.is_empty() && !entries.contains(&entry) {
            entries.push(entry);
        }
    }
    entries.join(":")
}

/// 补给后端的环境。从 Finder、Dock 或 launchd 启动时进程不经过用户的 shell：
/// 既拿不到启动脚本里导出的 provider 凭据（Agent 子进程按名字读取，缺了就直接失败），
/// PATH 也只剩系统目录，后端据此查找 claude/codex 会判定成未安装。
/// 这里只补本进程没有的键，从终端启动时环境已经齐全，不会被改写。
fn backend_environment() -> Vec<(String, String)> {
    let shell = login_shell_environment();
    let mut environment: Vec<(String, String)> = shell
        .iter()
        .filter(|(key, _)| key.as_str() != "PATH" && std::env::var_os(key.as_str()).is_none())
        .cloned()
        .collect();
    if let Some((_, path)) = shell.iter().find(|(key, _)| key.as_str() == "PATH") {
        environment.push(("PATH".to_owned(), merged_path(path)));
    }
    environment
}

/// 后端 sidecar：句柄只在退出时取走；事件循环收到 Terminated 后标记已退出，退出流程据此等待。
#[derive(Default)]
struct Backend {
    child: Mutex<Option<CommandChild>>,
    exited: Mutex<bool>,
    exited_changed: Condvar,
    quitting: AtomicBool,
}

impl Backend {
    fn mark_exited(&self) {
        *self.exited.lock().unwrap() = true;
        self.exited_changed.notify_all();
    }

    fn quitting(&self) -> bool {
        self.quitting.load(Ordering::SeqCst)
    }

    /// 应用退出时结束后端：先发 SIGINT（与终端里 Ctrl+C 相同），后端会取消进行中的回合、
    /// 结束它们的进程组并记录取消，再关闭服务；超时仍未退出才退回 SIGKILL。
    #[cfg(unix)]
    fn stop(&self) {
        self.quitting.store(true, Ordering::SeqCst);
        let Some(child) = self.child.lock().unwrap().take() else {
            return;
        };
        // 等待期间一直持有句柄，后端的 stdin 保持打开，不会因为 EOF 再收到第二个 SIGINT。
        if !self.interrupt_and_wait(child.pid()) {
            let _ = child.kill();
        }
    }

    /// Windows 上没有能发给无控制台子进程的 SIGINT。放掉句柄就关闭了后端的 stdin（sidecar 没开
    /// kill_on_drop，进程不会随句柄结束），后端读到 EOF 后走同一条优雅退出路径（-exit-on-stdin-eof）；
    /// 超时仍未退出才结束整棵进程树。
    #[cfg(windows)]
    fn stop(&self) {
        self.quitting.store(true, Ordering::SeqCst);
        let Some(child) = self.child.lock().unwrap().take() else {
            return;
        };
        let pid = child.pid();
        drop(child);
        let exited = self.exited.lock().unwrap();
        let (exited, _) = self
            .exited_changed
            .wait_timeout_while(exited, BACKEND_STOP_TIMEOUT, |exited| !*exited)
            .unwrap();
        if !*exited {
            kill_process_tree(pid);
        }
    }

    /// 发 SIGINT 并等后端退出，返回它是否已经退出。
    #[cfg(unix)]
    fn interrupt_and_wait(&self, pid: u32) -> bool {
        let exited = self.exited.lock().unwrap();
        if *exited {
            return true;
        }
        if !send_interrupt(pid) {
            return false;
        }
        let (exited, _) = self
            .exited_changed
            .wait_timeout_while(exited, BACKEND_STOP_TIMEOUT, |exited| !*exited)
            .unwrap();
        *exited
    }
}

/// 打包时配置了更新地址和公钥（tauri.conf.json 的 plugins.updater）才启用自动更新；
/// 本地开发和未配置的测试包里更新插件不注册，界面上的入口显示为不可用。
struct Updates {
    enabled: bool,
}

#[derive(serde::Serialize)]
struct UpdateInfo {
    enabled: bool,
    current: String,
    available: bool,
    version: Option<String>,
    notes: Option<String>,
    /// 查询失败的原因（网络、更新信息缺失等）：照常返回当前版本，界面据此给出友好提示。
    error: Option<String>,
}

fn updates_configured<R: Runtime>(app: &AppHandle<R>) -> bool {
    app.config()
        .plugins
        .0
        .get("updater")
        .and_then(|config| config.get("pubkey"))
        .and_then(|key| key.as_str())
        .is_some_and(|key| !key.trim().is_empty())
}

/// 查询有没有新版本。只读，不下载。
#[tauri::command]
async fn app_update_check(
    app: AppHandle,
    updates: State<'_, Updates>,
) -> Result<UpdateInfo, String> {
    let current = app.package_info().version.to_string();
    if !updates.enabled {
        return Ok(UpdateInfo { enabled: false, current, available: false, version: None, notes: None, error: None });
    }
    let checked = match app.updater() {
        Ok(updater) => updater.check().await.map_err(|error| error.to_string()),
        Err(error) => Err(error.to_string()),
    };
    let update = match checked {
        Ok(update) => update,
        Err(error) => {
            eprintln!("Milo: update check failed: {error}");
            return Ok(UpdateInfo { enabled: true, current, available: false, version: None, notes: None, error: Some(error) });
        }
    };
    Ok(UpdateInfo {
        enabled: true,
        current,
        available: update.is_some(),
        version: update.as_ref().map(|update| update.version.clone()),
        notes: update.and_then(|update| update.body),
        error: None,
    })
}

/// 下载并安装新版本后重启。顺序很重要：先下载并校验签名（失败时什么都没变），再走与退出
/// 相同的优雅流程停掉后端（取消进行中的回合、释放数据目录锁和端口，Windows 安装器也才能
/// 覆盖 milo-server.exe），最后安装并重启。安装失败也重启，回到旧版本而不是留一个没有后端的窗口。
#[tauri::command]
async fn app_update_install(
    app: AppHandle,
    updates: State<'_, Updates>,
    backend: State<'_, Arc<Backend>>,
) -> Result<(), String> {
    if !updates.enabled {
        return Err("updates are not configured".into());
    }
    let update = app
        .updater()
        .map_err(|error| error.to_string())?
        .check()
        .await
        .map_err(|error| error.to_string())?
        .ok_or_else(|| "already up to date".to_string())?;
    let bytes = update
        .download(|_, _| {}, || {})
        .await
        .map_err(|error| error.to_string())?;
    let backend = backend.inner().clone();
    let _ = tauri::async_runtime::spawn_blocking(move || backend.stop()).await;
    if let Err(error) = update.install(bytes) {
        eprintln!("Milo: update install failed: {error}");
    }
    app.request_restart();
    Ok(())
}

fn main() {
    let backend = Arc::new(Backend::default());
    let started = backend.clone();

    tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| {
            if let Some(window) = app.get_webview_window("main") {
                let _ = window.unminimize();
                let _ = window.set_focus();
            }
        }))
        .plugin(tauri_plugin_shell::init())
        // 界面是本地后端的 http 页面，WebKit/WebView2 里网页通知不可用；插件把 window.Notification
        // 换成系统原生通知（显示 Milo 名称和图标），capabilities/backend.json 只对本机后端页面放行。
        .plugin(tauri_plugin_notification::init())
        .manage(backend.clone())
        .invoke_handler(tauri::generate_handler![app_update_check, app_update_install])
        .setup(move |app| {
            let enabled = updates_configured(app.handle());
            if enabled {
                app.handle().plugin(tauri_plugin_updater::Builder::new().build())?;
            }
            app.manage(Updates { enabled });
            let downloads = Mutex::new(Vec::new());
            let window = WebviewWindowBuilder::new(app, "main", WebviewUrl::App("index.html".into()))
                .title("Milo")
                .inner_size(1280.0, 860.0)
                .min_inner_size(960.0, 640.0)
                .on_new_window(|url, _features| {
                    open_in_browser(&url);
                    NewWindowResponse::Deny
                })
                .on_download(move |webview, event| save_download(&webview, event, &downloads))
                .build()?;
            let loading_page = window
                .url()
                .ok()
                .filter(|url| url.scheme() != "about")
                .unwrap_or_else(bundled_loading_page);
            // -exit-on-stdin-eof：外壳持有 sidecar stdin 的唯一写端，外壳无论怎样退出（包括崩溃）
            // 内核都会关闭它，后端读到 EOF 后自己走 SIGINT 的优雅退出，不会残留占着数据目录锁。
            let (mut events, process) = app
                .shell()
                .sidecar("milo-server")?
                .args(["app", "-no-open", "-exit-on-stdin-eof", "-desktop"])
                .envs(backend_environment())
                .spawn()?;
            *started.child.lock().unwrap() = Some(process);
            tauri::async_runtime::spawn(async move {
                let mut opened = false;
                // 数据目录已被另一个实例占用时，本进程只报告对方地址就退出，属于正常结束。
                let mut attached = false;
                let mut last_line = String::new();
                let mut ended = None;
                while let Some(event) = events.recv().await {
                    match event {
                        CommandEvent::Stdout(bytes) | CommandEvent::Stderr(bytes) => {
                            let line = String::from_utf8_lossy(&bytes).trim().to_string();
                            if line.is_empty() {
                                continue;
                            }
                            last_line = line.clone();
                            // 在系统浏览器里登录完成后，后端请外壳把窗口切回前台。
                            if line == ACTIVATE_LINE {
                                let _ = window.unminimize();
                                let _ = window.show();
                                let _ = window.set_focus();
                                continue;
                            }
                            if opened {
                                continue;
                            }
                            if let Some(url) = backend_url(&line) {
                                if let Ok(parsed) = url.parse() {
                                    let _ = window.navigate(parsed);
                                    opened = true;
                                    attached = line.contains("already running");
                                }
                            }
                        }
                        CommandEvent::Error(message) => last_line = message,
                        CommandEvent::Terminated(payload) => {
                            ended = Some(payload);
                            break;
                        }
                        _ => {}
                    }
                }
                // 先通知退出流程，再碰窗口：退出时主线程正阻塞等待这里。
                started.mark_exited();
                if started.quitting() || attached {
                    return;
                }
                if opened {
                    // 界面打开后服务退出：带着原因跳回加载页，而不是留下一个请求全部失败的窗口。
                    let mut page = loading_page;
                    page.set_fragment(Some(&fragment_text(&stopped_detail(
                        ended.as_ref(),
                        &last_line,
                    ))));
                    let _ = window.navigate(page);
                } else {
                    let _ = window
                        .eval(&format!("window.__miloFailed({})", js_string(&last_line)));
                }
            });
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("Milo 窗口初始化失败")
        .run(move |app, event| {
            if let RunEvent::Exit = event {
                // 后端收尾期间先藏起窗口，不留一个卡住的界面；端口和数据目录锁随后端退出释放。
                if let Some(window) = app.get_webview_window("main") {
                    let _ = window.hide();
                }
                backend.stop();
            }
        });
}
