"""给用户发通知。真实环境走消息服务，这里写入 data/sent.log。"""
import datetime
import os

LOG = os.environ.get("SHOP_NOTIFY_LOG", os.path.join(os.path.dirname(os.path.dirname(__file__)), "data", "sent.log"))


def send(user_id, text):
    os.makedirs(os.path.dirname(LOG), exist_ok=True)
    with open(LOG, "a", encoding="utf-8") as f:
        f.write(f"{datetime.datetime.now().isoformat(timespec='seconds')}\tuser={user_id}\t{text}\n")
