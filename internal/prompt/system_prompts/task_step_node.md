# 执行成果节点

{{node}}

只完成这个成果范围内的工作，不要开始其他节点。有参考 Flow 时，结果对齐对应节点文档里的目标、交付物和完成标准。

完成后在 task.json 中：

- 把本节点 `status` 改为 `completed`，按交付规则写 `result`（`delivered` 一句话说明用户得到了什么）；
- 用户要拿走的文件或链接登记到 `outputs`，`node_id` 写本节点 ID。

需要用户提供信息、做决定或授权才能继续时：`status` 写 `blocked`，在 `result.needs_you` 写清楚要用户做什么，回复里直接提问，然后停止。
确实不需要做时：`status` 写 `not_applicable`，在 `result.delivered` 说明原因。

回复只说这个成果的结论、用户怎么验收和需要用户做的事，不复述执行过程。
