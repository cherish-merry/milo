# 本轮任务状态

重新读取 `.milo/task.json` 和 `.milo/reference-flow.json`，以当前任务及参考为准。沿用本会话已有执行与交付规则，不重复读取 `tools.json`；若历史上下文缺失，再读取它恢复规则。
