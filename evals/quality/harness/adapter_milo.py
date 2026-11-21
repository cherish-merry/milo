"""被测应用适配层：评测里唯一依赖 Milo 的代码。

只做五件事：构建带界面的 Milo、用隔离的数据目录启动、设置任务模式、用初始消息开一个任务、在浏览器里打开这个任务。
之后的一切（看进度、回答、确认、验收）都由模拟用户在界面上完成，记录的也只是界面。
Milo 的命令行参数、接口或界面入口变了，只改这个文件。
"""
import hashlib
import json
import os
import shutil
import socket
import subprocess
import time
import urllib.request

REPO = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
HEADERS = {"Sec-Fetch-Site": "same-origin", "X-Milo-Workspace": "1", "Content-Type": "application/json", "Accept-Language": "zh-CN"}
SRC_EXCLUDES = [".git", "web/node_modules", "web/dist", "internal/webui/dist", "desktop", "evals", "/milo", "*.log", ".milo", ".cache", "build"]


def _source_fingerprint():
    """当前工作区源码（含未提交改动）的指纹，用来复用已构建的二进制。"""
    head = subprocess.run(["git", "rev-parse", "HEAD"], cwd=REPO, capture_output=True, text=True).stdout.strip()
    diff = subprocess.run(["git", "diff", "HEAD", "--", "cmd", "internal", "web/src", "web/index.html", "go.mod", "go.sum"],
                          cwd=REPO, capture_output=True).stdout
    untracked = subprocess.run(["git", "ls-files", "--others", "--exclude-standard", "--", "cmd", "internal", "web/src"],
                               cwd=REPO, capture_output=True, text=True).stdout.split()
    h = hashlib.sha256(diff)
    for p in sorted(untracked):
        h.update(p.encode())
        h.update(open(os.path.join(REPO, p), "rb").read())
    return f"{head[:10]}-{h.hexdigest()[:10]}"


def build(eval_home, log=print):
    """在仓库外的副本里构建带界面的 Milo，产物和中间文件都不落在仓库里。返回二进制路径。"""
    fp = _source_fingerprint()
    out_dir = os.path.join(eval_home, "builds", fp)
    binary = os.path.join(out_dir, "milo")
    if os.path.exists(binary):
        return binary, fp
    src = os.path.join(eval_home, "builds", "src")
    os.makedirs(src, exist_ok=True)
    log(f"构建 Milo（{fp}）…")
    cmd = ["rsync", "-a", "--delete"] + [f"--exclude={x}" for x in SRC_EXCLUDES] + [REPO + "/", src + "/"]
    subprocess.run(cmd, check=True)
    nm = os.path.join(src, "web", "node_modules")
    if not os.path.exists(nm):
        os.symlink(os.path.join(REPO, "web", "node_modules"), nm)
    subprocess.run(["npm", "run", "build"], cwd=os.path.join(src, "web"), check=True, capture_output=True)
    dist = os.path.join(src, "internal", "webui", "dist")
    shutil.rmtree(dist, ignore_errors=True)
    shutil.copytree(os.path.join(src, "web", "dist"), dist)
    os.makedirs(out_dir, exist_ok=True)
    subprocess.run(["go", "build", "-tags", "miloui", "-o", binary, "./cmd/milo"], cwd=src, check=True)
    json.dump({"fingerprint": fp, "built_at": time.strftime("%Y-%m-%d %H:%M:%S")}, open(os.path.join(out_dir, "build.json"), "w"))
    return binary, fp


def _free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


class App:
    def __init__(self, binary, data_dir, log_path):
        self.data_dir = data_dir
        self.port = _free_port()
        self.base = f"http://127.0.0.1:{self.port}"
        os.makedirs(data_dir, exist_ok=True)
        self.log = open(log_path, "w")
        self.proc = subprocess.Popen([binary, "serve", "-data", data_dir, "-project", data_dir, "-port", str(self.port)],
                                     stdout=self.log, stderr=subprocess.STDOUT, cwd=data_dir, start_new_session=True)
        for _ in range(300):
            try:
                self._call("GET", "/api/tasks?view=summary")
                return
            except Exception:
                time.sleep(0.1)
        raise RuntimeError(f"Milo 没有启动，见 {log_path}")

    def _call(self, method, path, body=None):
        data = None if body is None else json.dumps(body).encode()
        req = urllib.request.Request(self.base + path, data=data, method=method, headers=dict(HEADERS, Host=f"127.0.0.1:{self.port}"))
        with urllib.request.urlopen(req, timeout=60) as resp:
            raw = resp.read()
            return json.loads(raw) if raw else None

    def set_mode(self, mode):
        """任务模式：outcomes = 成果模式（Beta），chat = 基础对话。只影响之后新建的任务。"""
        self._call("PUT", "/api/settings/features", {"outcomes": mode == "outcomes"})

    def runtimes(self):
        return self._call("GET", "/api/runtimes")

    def start_task(self, workspace, first_message, runtime, model=None):
        """用初始消息开任务，相当于用户在新建页选好文件夹和模型后发出第一条消息。"""
        ws = self._call("POST", "/api/workspaces", {"path": workspace, "name": os.path.basename(workspace)})
        body = {"goal": first_message, "images": [], "runtime": runtime, "workspace_id": ws["id"], "permission_mode": "auto"}
        if model:
            body["model"] = model
        return self._call("POST", "/api/tasks", body)["task"]["id"]

    def open_task_ui(self, driver, first_message):
        """在浏览器里打开这个任务：首页 → 任务列表里的这一项。"""
        driver.cmd(cmd="goto", url=self.base + "/")
        for _ in range(40):
            r = driver.cmd(cmd="click", role="button", name=first_message[:20])
            if not r.get("ok"):
                r = driver.cmd(cmd="click", css='nav[aria-label="任务列表"] button')
            if r.get("ok"):
                return
            time.sleep(0.5)
        raise RuntimeError("界面上没找到刚创建的任务")

    def stop(self):
        try:
            os.killpg(self.proc.pid, 15)
            self.proc.wait(15)
        except Exception:
            try:
                os.killpg(self.proc.pid, 9)
            except Exception:
                pass
        self.log.close()
