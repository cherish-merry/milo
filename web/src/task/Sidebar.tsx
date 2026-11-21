import { ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'
// 样式在 sidebar.css，由 TaskWorkspace 在 tasks.css 之后引入，保证层叠顺序。

// 左栏里群段和任务段共用的小件（行本身见 TaskListRow / TaskFolders / TeamViews 的 GroupSection）。

// 段标题：12/600 的灰字，右侧一个 24px 的图标钮（拉群、看归档、返回）。
export function SidebarHeading({ title, action }: { title: string; action?: { label: string; icon: ReactNode; onClick: () => void } }) {
  return <div className="sidebar-heading"><h2>{title}</h2>{action && <button type="button" className="sidebar-iconbtn" title={action.label} aria-label={action.label} onClick={action.onClick}>{action.icon}</button>}</div>
}

// 折叠行：「展开显示」「收起」，群下和目录下超过 5 个任务时出现；尾随箭头展开时转 90°。
export function SidebarFold({ label, expanded, controls, onClick }: { label: string; expanded: boolean; controls?: string; onClick: () => void }) {
  return <button type="button" className="sidebar-fold" aria-expanded={expanded} aria-controls={controls} onClick={onClick}>{label}<ChevronRight size={13} aria-hidden="true" /></button>
}

// 空状态：一句灰字，和行同一缩进。
export function SidebarEmpty({ children }: { children: ReactNode }) { return <p className="sidebar-empty">{children}</p> }
