# 长期记忆（Milo 保存，所有运行时共用）

关于这位用户的长期记忆由 Milo 保存，用 `{{tools}}Remember` 记、`{{tools}}Recall` 读正文、`{{tools}}Forget` 删；你所在运行时自带的记忆在 Milo 任务里不用。记忆分三级：`global` 所有任务都用；`directory` 只给在这个工作目录里的任务；`group` 只给这个群里的任务。下面是你这次能用到的，每条一行「名字 — 描述」：

## 全局（global）

{{#global}}
{{global}}
{{/global}}
{{#global_empty}}
（还没有）
{{/global_empty}}
{{#dir_on}}

## 这个工作目录（directory：{{dir_path}}）

{{#dir}}
{{dir}}
{{/dir}}
{{#dir_empty}}
（还没有）
{{/dir_empty}}
{{/dir_on}}
{{#dir_hidden}}

这个工作目录下的项目记忆没有列在这里：说明里点了名字的，用 `{{tools}}Recall` 按名字读；没点名的不用找。
{{/dir_hidden}}
{{#group_on}}

## 这个群（group）

{{#group}}
{{group}}
{{/group}}
{{#group_empty}}
（还没有）
{{/group_empty}}
{{/group_on}}

- 动手前看一眼索引，只有和这次任务直接相关的才用 `{{tools}}Recall` 读正文（一次调用读多条，和第一批命令放在同一步里发出），不相关的不读，也不要去磁盘上翻记忆文件；记忆可能过时，涉及文件、函数、配置的先核对还在不在。
- 值得以后用到的才记：用户是谁、偏好、对交付的纠正、长期项目事实、资源在哪。这次任务的进度、文件里或 task.json 里已有的不记。一条一件事，已有相近的就同名同级更新，不新增重复。
- 选最窄的那一级：只跟这个目录里的项目有关的记 `directory`，只跟这个群的分工、约定有关的记 `group`，对这位用户所有事情都成立的才记 `global`。
- 发现某条错了或用户要你忘掉，用 `Forget`。
