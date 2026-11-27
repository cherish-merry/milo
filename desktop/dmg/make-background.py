"""生成 Milo dmg 窗口背景（1x/2x 合成一张 tiff）。改了文案或布局后重跑：
    python3 desktop/dmg/make-background.py
需要 Pillow；坐标与 dmg-settings.py 里的图标位置对应。"""
import os
import subprocess
import sys
from PIL import Image, ImageDraw, ImageFont

W, H = 660, 480
here = os.path.dirname(os.path.abspath(__file__))
FONT = "/System/Library/Fonts/Hiragino Sans GB.ttc"


def font(size, s):
    return ImageFont.truetype(FONT, int(size * s), index=0)


def draw(s):
    img = Image.new("RGB", (int(W * s), int(H * s)), (250, 250, 252))
    d = ImageDraw.Draw(img)
    S = lambda v: int(v * s)
    ink, sub, accent = (28, 28, 32), (110, 110, 120), (10, 110, 245)

    d.text((S(W / 2), S(48)), "把 Milo 拖进「应用程序」即可安装", fill=ink, font=font(20, s), anchor="mm")

    # 图标中心 (165,160) 与 (495,160)，箭头画在两者之间
    y = S(160)
    d.line([(S(256), y), (S(392), y)], fill=accent, width=S(4))
    d.polygon([(S(408), y), (S(388), y - S(12)), (S(388), y + S(12))], fill=accent)

    # 首次打开引导
    box = (S(32), S(272), S(528), S(H - 24))
    d.rounded_rectangle(box, radius=S(12), fill=(255, 255, 255), outline=(225, 225, 232), width=max(1, S(1)))
    d.text((S(56), S(296)), "首次打开提示「无法验证 / 未打开」？只需放行一次：", fill=ink, font=font(15, s))
    steps = [
        "①  在提示框点「完成」",
        "②  打开 系统设置 → 隐私与安全性，滑到最下方",
        "③  在「已阻止打开 Milo」旁点「仍要打开」，输入开机密码",
        "④  之后双击就能直接启动，自动更新也不会再拦",
    ]
    for i, t in enumerate(steps):
        d.text((S(64), S(332 + i * 28)), t, fill=sub, font=font(14, s))
    return img


def main():
    one, two = os.path.join(here, "background.png"), os.path.join(here, "background@2x.png")
    draw(1).save(one, dpi=(72, 72))
    draw(2).save(two, dpi=(144, 144))
    if sys.platform == "darwin":
        subprocess.check_call(["tiffutil", "-cathidpicheck", one, two, "-out", os.path.join(here, "background.tiff")])


if __name__ == "__main__":
    main()
