import { BookCheck, Sunrise, FlaskConical, GitCompareArrows, HeartPulse, Newspaper, NotebookPen, Telescope, type LucideIcon } from 'lucide-react'
import type { AutomationInput } from './automation'

export type TemplateTag = 'workspace' | 'web' | 'feishu' | 'quiet' | 'script' | 'edit'
export type AutomationTemplate = { id: string; group: 'dev' | 'radar' | 'office' | 'watch'; icon: LucideIcon; title: [string, string]; description: [string, string]; tags: TemplateTag[]; input: Partial<AutomationInput> }

export const templateGroups: { id: AutomationTemplate['group']; title: [string, string] }[] = [
  { id: 'dev', title: ['研发', 'Engineering'] },
  { id: 'radar', title: ['信息雷达', 'Radar'] },
  { id: 'office', title: ['飞书与办公', 'Office'] },
  { id: 'watch', title: ['本机巡检', 'Local checks'] },
]

export function tagText(tag: TemplateTag, zh: boolean) {
  const text: Record<TemplateTag, [string, string]> = { workspace: ['需要项目目录', 'Needs a folder'], web: ['联网搜索', 'Web search'], feishu: ['飞书', 'Feishu'], quiet: ['没事不说话', 'Quiet when idle'], script: ['仅运行脚本', 'Script only'], edit: ['先改一处', 'Edit first'] }
  return text[tag][zh ? 0 : 1]
}

// 模板只预填表单；带「先改一处」的模板在提示词第一行留了需要替换的内容。
export const automationTemplates: AutomationTemplate[] = [
  {
    id: 'test-patrol', group: 'dev', icon: FlaskConical, title: ['测试夜巡', 'Nightly tests'], description: ['每晚跑一遍测试，全绿时安静，失败时给出原因和修复建议', 'Run the test suite nightly; stay quiet when green, explain failures otherwise'], tags: ['workspace', 'quiet'],
    input: { cron: '0 2 * * *', quiet: true, prompt: `运行这个项目的测试，并汇报结果。
- 先从 README、Makefile 或 package.json 找到项目平时使用的测试命令，完整跑一遍
- 全部通过时，一句话说明跑了哪些测试、用时多少
- 有失败时逐个列出：失败的用例、报错要点、最可能的原因和涉及的文件
- 能确定的修复写成建议补丁放在回复里，不要直接提交、推送或修改主分支` },
  },
  {
    id: 'change-review', group: 'dev', icon: GitCompareArrows, title: ['改动预审', 'Change review'], description: ['工作日上午过一遍最近的提交，按严重程度列出有依据的风险', 'Review recent commits every weekday morning and rank evidenced risks'], tags: ['workspace'],
    input: { cron: '30 10 * * 1-5', prompt: `预审这个仓库最近 24 小时的新改动（周一覆盖整个周末）。
- 用 git 查看各分支新增的提交，按分支归纳每组改动的目的
- 只指出有依据的问题：逻辑错误、安全隐患、数据或配置风险、兼容性破坏，写明文件和行号
- 按「必须修 / 建议改 / 可以忽略」分级；没有发现问题就直接说没有
- 只输出结论，不要修改代码，也不要在代码平台上评论` },
  },
  {
    id: 'industry-brief', group: 'radar', icon: Newspaper, title: ['行业速递', 'Industry brief'], description: ['每个工作日早上汇总你关注方向的新动态，每条说明为什么值得看', 'A weekday morning digest of your field, each item with why it matters'], tags: ['web', 'edit', 'quiet'],
    input: { cron: '0 9 * * 1-5', quiet: true, prompt: `关注方向：（改成你关心的方向，例如：AI Agent、休闲游戏出海）

搜索这个方向过去 24 小时的新动态（周一覆盖整个周末），整理成一份速递。
- 只收有实质内容的消息：产品发布、研究成果、政策、融资和有分量的讨论；软文和转载不收
- 每条先用一句话说清发生了什么，再用一句话说明为什么值得关注，附上来源链接
- 同一件事有多个来源时合并成一条；拿不准的信息标明「待核实」
- 没有值得看的消息就直接说，不要凑数` },
  },
  {
    id: 'competitor-weekly', group: 'radar', icon: Telescope, title: ['竞品周报', 'Competitor weekly'], description: ['每周一整理竞品上周的动作，并判断对我们的影响', 'Every Monday, summarize last week’s competitor moves and their impact on us'], tags: ['web', 'edit'],
    input: { cron: '30 9 * * 1', prompt: `竞品名单：（改成你要追踪的产品，例如：产品 A、产品 B）

整理这些竞品过去一周的动态。
- 覆盖版本更新、新功能、定价、运营活动和用户反馈，每条注明来源
- 区分官方发布和第三方报道，传闻单独标出
- 最后给出「对我们的影响」：值得跟进的、需要警惕的、可以忽略的` },
  },
  {
    id: 'feishu-morning', group: 'office', icon: Sunrise, title: ['飞书晨报', 'Feishu morning brief'], description: ['工作日早上汇总今天的日程、到期任务和没回的消息', 'Each weekday morning: today’s meetings, due tasks and unanswered messages'], tags: ['feishu'],
    input: { cron: '45 8 * * 1-5', prompt: `用飞书帮我整理今天的晨报。
- 今天的日程：时间、会议主题，以及需要我提前准备的内容
- 我负责的未完成任务，按截止时间排序，标出今天到期和已经逾期的
- 过去一天里 @我 或私聊我、但我还没回复的消息，概括要点和对方的期望
最后用不超过三行写出今天最该先做的事。` },
  },
  {
    id: 'weekly-report', group: 'office', icon: NotebookPen, title: ['周报草稿', 'Weekly report draft'], description: ['周五下午根据本周的提交和文档变化起草周报', 'Draft the weekly report from this week’s commits and document changes'], tags: ['workspace'],
    input: { cron: '0 16 * * 5', prompt: `根据这个目录本周的变化整理一份周报草稿。
- 依据 git 提交记录和本周修改过的文档，不写没有痕迹的内容，每项注明依据
- 分成「本周完成」「进行中」「下周计划」「需要协调」四部分，每部分不超过五条
- 用结果说话（做成了什么、影响了谁），不罗列琐碎操作
- 判断不了的地方留空并标注，方便我补充` },
  },
  {
    id: 'service-health', group: 'watch', icon: HeartPulse, title: ['服务健康检查', 'Service health check'], description: ['每 30 分钟在本机跑一段检查脚本，只有发现问题时才记录和通知', 'Run a local check script every 30 minutes; only problems are reported'], tags: ['script', 'quiet', 'edit'],
    input: { cron: '*/30 * * * *', mode: 'script', quiet: true, script: `# 只在发现问题时输出；没有输出表示一切正常。
# 把地址改成你要检查的服务。
curl -fsS --max-time 5 http://127.0.0.1:8080/healthz >/dev/null || echo "服务没有响应：http://127.0.0.1:8080/healthz"
df -h / | awk 'NR==2 && $5+0 > 90 { print "系统盘使用率 " $5 }'` },
  },
  {
    id: 'docs-checkup', group: 'watch', icon: BookCheck, title: ['文档体检', 'Docs checkup'], description: ['每月初检查目录里的文档，找出过期、失效和互相矛盾的内容', 'Monthly scan for stale, broken or contradictory documentation'], tags: ['workspace'],
    input: { cron: '0 10 1 * *', prompt: `检查这个目录里的文档，找出需要维护的内容。
- 过期信息：旧版本号、已经不存在的命令或配置、失效链接
- 互相矛盾或重复的说明，指出各自的位置
- 每个问题写明文件路径和位置、判断依据，以及建议怎么改
- 只输出体检清单，不要直接修改文档` },
  },
]
