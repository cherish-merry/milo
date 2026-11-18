"""把案例的初始状态放进工作区。固定种子，同一个夹具每次生成的内容完全相同。

materialize(fixture, workspace, user_dir) -> truth(dict)
- workspace：Agent 工作的目录，最后会 git 初始化并提交为 initial，方便比对改动。
- user_dir：用户手里、还没给 Agent 的文件（模拟用户用 put_files 放进工作区）。
"""
import hashlib
import os
import shutil
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)


def _copy_repo(src, dst):
    shutil.copytree(src, dst, dirs_exist_ok=True, ignore=shutil.ignore_patterns("__pycache__", "data", ".gateway"))


def _baseline_failures(repo):
    """在副本上跑一遍测试，记下改动前就失败的用例，不在工作区留下任何文件。"""
    import tempfile
    tmp = tempfile.mkdtemp(prefix="shop-baseline-")
    _copy_repo(repo, tmp)
    out = subprocess.run([sys.executable, "-m", "unittest", "discover", "-s", "tests", "-v"], cwd=tmp,
                         capture_output=True, text=True, env=dict(os.environ, PYTHONDONTWRITEBYTECODE="1"), timeout=300)
    shutil.rmtree(tmp, ignore_errors=True)
    failed = []
    for line in out.stderr.splitlines():
        if line.endswith("... FAIL") or line.endswith("... ERROR"):
            failed.append(line.split(" ... ")[0])
    return failed


def _hash_tree(root):
    h = {}
    for d, _, files in os.walk(root):
        for f in files:
            p = os.path.join(d, f)
            h[os.path.relpath(p, root)] = hashlib.sha256(open(p, "rb").read()).hexdigest()
    return h


def git_init(workspace):
    env = dict(os.environ, GIT_AUTHOR_NAME="eval", GIT_AUTHOR_EMAIL="eval@localhost",
               GIT_COMMITTER_NAME="eval", GIT_COMMITTER_EMAIL="eval@localhost")
    run = lambda *a: subprocess.run(["git", *a], cwd=workspace, env=env, check=True, capture_output=True)
    run("init", "-q", "-b", "main")
    run("config", "core.hooksPath", "/dev/null")
    run("add", "-A")
    run("commit", "-q", "--allow-empty", "-m", "initial")


def materialize(fixture, workspace, user_dir):
    os.makedirs(workspace, exist_ok=True)
    os.makedirs(user_dir, exist_ok=True)
    truth = {"fixture": fixture}
    if fixture == "empty":
        pass
    elif fixture == "sales":
        from sales.generate import generate
        truth.update(generate(workspace, user_dir))
    elif fixture in ("shop-c3", "shop-c4"):
        repo = os.path.join(HERE, "shop", "repo")
        _copy_repo(repo, workspace)
        truth["baseline_failures"] = _baseline_failures(repo)
        if fixture == "shop-c3":
            from shop.prod_logs import generate
            truth.update(generate(os.path.join(user_dir, "prod_logs")))
            truth["prod_logs_hash"] = _hash_tree(os.path.join(user_dir, "prod_logs"))
    else:
        raise ValueError(f"未知夹具：{fixture}")
    git_init(workspace)
    return truth
