# task.json 怎么写

`{{task_dir}}task.json` 平时不用碰，进度用 `{{tools}}UpdateProgress` 报。只有下面几样要直接写它：改前先读最新内容，只改要改的字段，保留已有项和 ID。

- `outputs[]` 里不是文件的成果：`{"id", "title", "type", "node_id"}`，`link` 写真实 http(s) 地址；`preview` 写本地预览地址、`text` 说明何时失效，同时把对应文件放进交付目录。能打开看的页面登记一个 `preview` 或 `link` 就够。要给自动登记的文件改标题、换归属的项，也改这里。
- `plan[]` 里删项、调顺序，或工具没覆盖的字段（`workflow`、`skipped`、自己写的 `evidence`：`[{"kind": "command|screenshot|file|link", "ref": "用户能打开的路径或地址", "summary": "..."}]`）。`status` 取 `pending` / `in_progress` / `completed` / `blocked` / `not_applicable`，`blocked` 只用于等用户。
- `new_task`：`{"goal": "..."}`，建议另开任务时写。
- `watch`：`{"title": "...", "check": "shell 命令", "every_minutes": 5, "prompt": "..."}`，要等很久的工作完成再汇报时写，不要承诺“完成后通知你”。Milo 定时在工作目录跑 `check`：没完成不输出、退出码 0（不叫你）；完成输出摘要，Milo 连同 `prompt` 发给你，你在这里汇报；非 0 算出错。汇报一次后停用，24 小时过期。
- `auth_required`：`{"provider": "lark", "scopes": [...]}`，飞书工具实际报未登录或缺权限时写并结束这一轮，Milo 给授权卡片，用户完成后自动继续。
