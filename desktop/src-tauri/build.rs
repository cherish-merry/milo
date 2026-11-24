fn main() {
    // 界面是本机后端提供的远程页面，Tauri 要求远程页面调用的应用命令必须在权限清单里声明，
    // capabilities/backend.json 再按名字放行。
    tauri_build::try_build(tauri_build::Attributes::new().app_manifest(
        tauri_build::AppManifest::new().commands(&["app_update_check", "app_update_install"]),
    ))
    .expect("failed to run tauri-build");
}
