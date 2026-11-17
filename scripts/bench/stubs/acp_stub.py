#!/usr/bin/env python3
"""Deterministic stand-in for claude/codex/grok/dsh used by the Milo perf suite.

* `--help` style invocations print the capability strings Milo's discovery looks for,
  after STUB_HELP_MS (per-binary overrides: STUB_HELP_MS_<NAME>, e.g. STUB_HELP_MS_DSH=820).
* Otherwise it speaks ACP (JSON-RPC over stdio) like `grok agent stdio` / `dsh --profile acp`:
  it sleeps STUB_STARTUP_MS before answering anything (process + runtime start-up), then serves
  any number of turns until stdin closes, so it also works with a reused process.
* session/prompt streams STUB_CHUNKS agent_message_chunk updates every STUB_CHUNK_MS ms. Each
  chunk carries a `MARK<epoch-ms>` stamp so a UI probe can measure push latency. When
  STUB_WRITE=1 it writes `stub-<session8>-<n>.txt` into the cwd at the start of the turn
  (used by the parallel workspace-attribution check).
  STUB_CHUNKS_PER_MESSAGE (default 1) groups that many chunks under one messageId, like a real
  agent streaming one message token by token (the streaming-latency probe uses one message per turn).
No network, no credentials, no model calls.
"""
import json, os, sys, time, threading, uuid

name = os.path.basename(sys.argv[1] if len(sys.argv) > 1 else sys.argv[0]).upper().replace('-', '_')
args = sys.argv[2:]

def env_ms(key, default=0):
    v = os.environ.get(f"{key}_{name}", os.environ.get(key, str(default)))
    try:
        return float(v) / 1000.0
    except ValueError:
        return default / 1000.0

HELP = {
    'CLAUDE': "--output-format --session-id --resume --json-schema --tools --permission-mode --permission-prompts --strict-mcp-config --disable-slash-commands",
    'CODEX': "--cd --json --output-schema --model --image --skip-git-repo-check",
    'GROK': "agent stdio --always-approve --no-leader",
    'DSH': "dsh: Agent Client Protocol server",
}
if '--help' in args or '-h' in args:
    time.sleep(env_ms('STUB_HELP_MS'))
    print(HELP.get(name, '--help'))
    sys.exit(0)

time.sleep(env_ms('STUB_STARTUP_MS'))
out_lock = threading.Lock()
def send(msg):
    with out_lock:
        sys.stdout.write(json.dumps(msg) + "\n")
        sys.stdout.flush()

chunks = int(os.environ.get('STUB_CHUNKS', '5'))
chunk_s = env_ms('STUB_CHUNK_MS', 20)
per_message = max(1, int(os.environ.get('STUB_CHUNKS_PER_MESSAGE', '1')))
write = os.environ.get('STUB_WRITE') == '1'
cwd_by_session = {}
cancelled = set()
turns = 0

def run_prompt(rid, sid):
    global turns
    turns += 1
    if write:
        cwd = cwd_by_session.get(sid, os.getcwd())
        with open(os.path.join(cwd, f"stub-{sid[:8]}-{turns}.txt"), 'w') as f:
            f.write(f"written by {sid} turn {turns}\n")
    for i in range(chunks):
        if i % per_message == 0:
            mid = str(uuid.uuid4())  # 默认每段一个消息；STUB_CHUNKS_PER_MESSAGE>1 时一条消息逐段流式输出
        if sid in cancelled:
            break
        time.sleep(chunk_s)
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {
            "sessionUpdate": "agent_message_chunk", "messageId": mid,
            "content": {"type": "text", "text": f"chunk {i} MARK{int(time.time()*1000)}\n"}}}})
    reason = "cancelled" if sid in cancelled else "end_turn"
    cancelled.discard(sid)
    send({"jsonrpc": "2.0", "id": rid, "result": {"stopReason": reason}})

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        msg = json.loads(line)
    except ValueError:
        continue
    method, rid, params = msg.get('method'), msg.get('id'), msg.get('params') or {}
    if method == 'initialize':
        send({"jsonrpc": "2.0", "id": rid, "result": {"protocolVersion": 1, "agentCapabilities": {
            "promptCapabilities": {"image": False}, "sessionCapabilities": {"resume": {}}},
            "_meta": {"defaultAuthMethodId": "stub"}}})
    elif method == 'authenticate':
        send({"jsonrpc": "2.0", "id": rid, "result": {}})
    elif method == 'session/new':
        sid = str(uuid.uuid4())
        cwd_by_session[sid] = params.get('cwd') or os.getcwd()
        send({"jsonrpc": "2.0", "id": rid, "result": {"sessionId": sid, "configOptions": []}})
    elif method in ('session/resume', 'session/load'):
        sid = params.get('sessionId', '')
        cwd_by_session[sid] = params.get('cwd') or os.getcwd()
        send({"jsonrpc": "2.0", "id": rid, "result": {"configOptions": []}})
    elif method == 'session/set_config_option':
        send({"jsonrpc": "2.0", "id": rid, "result": {"configOptions": []}})
    elif method == 'session/prompt':
        threading.Thread(target=run_prompt, args=(rid, params.get('sessionId', '')), daemon=True).start()
    elif method == 'session/cancel':
        cancelled.add(params.get('sessionId', ''))
    elif method == 'session/close':
        send({"jsonrpc": "2.0", "id": rid, "result": {}})
    elif rid is not None and method:
        send({"jsonrpc": "2.0", "id": rid, "error": {"code": -32601, "message": "unsupported " + method}})
