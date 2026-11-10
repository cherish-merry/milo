// 界面和后端在同一台电脑上，按浏览器所在的系统决定快捷键和路径示例的写法。
const platform = typeof navigator === 'undefined' ? '' : navigator.platform || navigator.userAgent

export const isMac = /Mac|iPhone|iPad/.test(platform)
export const isWindows = /Win/.test(platform)

// 撤销等快捷键的修饰键：macOS 是 ⌘，其余系统是 Ctrl。
export const modKey = isMac ? '⌘' : 'Ctrl+'

// 工作空间路径输入框的示例。
export const pathExample = isWindows ? 'C:\\Users\\…\\project' : '/Users/…/project'
