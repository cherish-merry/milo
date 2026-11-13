{{#plan}}# 本轮任务状态

{{#state}}计划状态：{{state}}。

{{/state}}当前计划：
{{plan}}{{/plan}}

{{#automation}}（自动化运行：「{{title}}」，触发时间 {{time}}{{#missed}}；这是补跑，计划时间到达时 Milo 没有运行{{/missed}}{{#quiet}}；开启了「无更新不提醒」{{/quiet}}。）{{/automation}}

{{#files}}（用户随消息上传了附件，已保存在工作目录中，需要时直接读取：
{{files}}）{{/files}}

{{#count}}（系统说明：待发送的图片超出单轮输入上限，较早的 {{count}} 张未随本轮发送；需要时请用户重新上传。）{{/count}}
