# dmgbuild 配置：由 scripts/package-mac.sh 调用，
#   -D app=<Milo.app> -D readme=<先读我.txt> -D background=<background.tiff>
# 不依赖 Finder/AppleScript，打包机无需授予自动化权限。坐标与 make-background.py 对应。
import os

app = defines["app"]  # noqa: F821  dmgbuild 注入
readme = defines["readme"]  # noqa: F821

format = "UDZO"
filesystem = "HFS+"
files = [app, readme]
symlinks = {"Applications": "/Applications"}

background = defines["background"]  # noqa: F821
window_rect = ((200, 120), (660, 480))
default_view = "icon-view"
show_status_bar = False
show_tab_view = False
show_toolbar = False
show_pathbar = False
show_sidebar = False
icon_size = 96
text_size = 13
icon_locations = {
    "Milo.app": (165, 160),
    "Applications": (495, 160),
    os.path.basename(readme): (595, 360),
}
