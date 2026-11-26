import type { ReactNode, SVGProps } from 'react'
import './milo-icons.css'

// Milo 自己的一套界面图标：24 画布、1.75 描边、圆头圆角，每个图标带一块淡色「底面」（.mi-duo）。
// 平时底面是当前色的 14%；所在项被选中时（aria-current / aria-pressed）底面换成品牌色，描边也随之变色（见 milo-icons.css）。
// 接口和 lucide-react 一致（size、className、aria-*），替换时只改 import。
export type IconProps = Omit<SVGProps<SVGSVGElement>, 'ref'> & { size?: number | string; strokeWidth?: number | string }

function icon(name: string, duo: ReactNode, line: ReactNode) {
  function Icon({ size = 24, strokeWidth = 1.75, className, ...rest }: IconProps) {
    return <svg xmlns="http://www.w3.org/2000/svg" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={strokeWidth} strokeLinecap="round" strokeLinejoin="round" className={`milo-icon milo-icon-${name}${className ? ` ${className}` : ''}`} aria-hidden={rest['aria-label'] ? undefined : true} {...rest}>
      <g className="mi-duo" fill="currentColor" stroke="none">{duo}</g>
      {line}
    </svg>
  }
  Icon.displayName = `MiloIcon(${name})`
  return Icon
}

// 新建：圆角方块 + 加号
export const NewTask = icon('new', <rect x="3.5" y="3.5" width="17" height="17" rx="5.5" />, <><rect x="3.5" y="3.5" width="17" height="17" rx="5.5" /><path d="M12 8.5v7M8.5 12h7" /></>)
// 自动化：表盘 + 右上角循环箭头
export const Automation = icon('automation', <circle cx="11.5" cy="12.5" r="8" />, <><path d="M19.4 10.6A8 8 0 1 1 15.8 5.7" /><path d="M19.5 3.5v3.5H16" /><path d="M11.5 8.5v4l2.75 1.75" /></>)
// 插件：插头
export const Plugin = icon('plugin', <path d="M6.5 8h11v3.5a5.5 5.5 0 0 1-11 0Z" />, <><path d="M9 3.5V8M15 3.5V8" /><path d="M6.5 8h11v3.5a5.5 5.5 0 0 1-11 0Z" /><path d="M12 17v3.5" /></>)
// 角色：两个人
export const Roles = icon('roles', <circle cx="9" cy="8.5" r="3.5" />, <><circle cx="9" cy="8.5" r="3.5" /><path d="M3 19.5c.7-3.1 3-5 6-5s5.3 1.9 6 5" /><path d="M15.5 5.2a3.5 3.5 0 0 1 0 6.6" /><path d="M17.6 14.9c1.8.7 3 2.3 3.4 4.6" /></>)
// 群：两个对话气泡
export const Group = icon('group', <path d="M4 7a3 3 0 0 1 3-3h6a3 3 0 0 1 3 3v3a3 3 0 0 1-3 3H9.5L6 15.5V13a3 3 0 0 1-2-2.8Z" />, <><path d="M4 7a3 3 0 0 1 3-3h6a3 3 0 0 1 3 3v3a3 3 0 0 1-3 3H9.5L6 15.5V13a3 3 0 0 1-2-2.8Z" /><path d="M19 9.2a2.5 2.5 0 0 1 1 2v3.3a2.5 2.5 0 0 1-2 2.4v2.6l-3.2-2.5H12a2.5 2.5 0 0 1-2-1" /></>)
// 收起 / 展开侧栏：带侧栏的窗口 + 方向箭头
export const SidebarClose = icon('sidebar', <path d="M7.5 4.5h2v15h-2a4 4 0 0 1-4-4v-7a4 4 0 0 1 4-4Z" />, <><rect x="3.5" y="4.5" width="17" height="15" rx="4" /><path d="M9.5 4.5v15" /><path d="M15.5 10l-2 2 2 2" /></>)
export const SidebarOpen = icon('sidebar', <path d="M7.5 4.5h2v15h-2a4 4 0 0 1-4-4v-7a4 4 0 0 1 4-4Z" />, <><rect x="3.5" y="4.5" width="17" height="15" rx="4" /><path d="M9.5 4.5v15" /><path d="M13.5 10l2 2-2 2" /></>)
// 设置：两条滑杆
export const SettingsIcon = icon('settings', <><circle cx="15" cy="8" r="2.5" /><circle cx="9" cy="16" r="2.5" /></>, <><path d="M4 8h8.5M17.5 8H20M4 16h2.5M11.5 16H20" /><circle cx="15" cy="8" r="2.5" /><circle cx="9" cy="16" r="2.5" /></>)
// 深色 / 浅色
export const MoonIcon = icon('moon', <path d="M19.5 14.6A7.5 7.5 0 0 1 9.4 4.5a7.8 7.8 0 1 0 10.1 10.1Z" />, <path d="M19.5 14.6A7.5 7.5 0 0 1 9.4 4.5a7.8 7.8 0 1 0 10.1 10.1Z" />)
export const SunIcon = icon('sun', <circle cx="12" cy="12" r="4" />, <><circle cx="12" cy="12" r="4" /><path d="M12 3v1.5M12 19.5V21M3 12h1.5M19.5 12H21M5.6 5.6l1.1 1.1M17.3 17.3l1.1 1.1M5.6 18.4l1.1-1.1M17.3 6.7l1.1-1.1" /></>)
// 归档
export const ArchiveIcon = icon('archive', <rect x="3.5" y="4" width="17" height="5" rx="1.75" />, <><rect x="3.5" y="4" width="17" height="5" rx="1.75" /><path d="M5 9v8a3 3 0 0 0 3 3h8a3 3 0 0 0 3-3V9" /><path d="M10 13h4" /></>)
// 加号（小动作按钮用，没有底面）
export const PlusIcon = icon('plus', null, <path d="M12 5.5v13M5.5 12h13" />)
// 附件：回形针
export const AttachIcon = icon('attach', null, <path d="m20 11.5-7.8 7.8a5 5 0 0 1-7.1-7.1l8.2-8.2a3.4 3.4 0 0 1 4.8 4.8l-8 8a1.7 1.7 0 0 1-2.4-2.4l7.3-7.3" />)
// 发送：向上的箭头
export const SendIcon = icon('send', null, <path d="M12 19V5.5M6 11l6-6 6 6" />)
// 文件夹（工作空间）
export const FolderIcon = icon('folder', <path d="M3.5 8.5h17V17a3 3 0 0 1-3 3h-11a3 3 0 0 1-3-3Z" />, <path d="M3.5 7a3 3 0 0 1 3-3h3l2 2.5h6a3 3 0 0 1 3 3V17a3 3 0 0 1-3 3h-11a3 3 0 0 1-3-3Z" />)
// 搜索
export const SearchIcon = icon('search', <circle cx="11" cy="11" r="6.5" />, <><circle cx="11" cy="11" r="6.5" /><path d="m20 20-4.4-4.4" /></>)
