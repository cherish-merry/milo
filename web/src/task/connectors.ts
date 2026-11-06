import { useEffect, useSyncExternalStore } from 'react'
import { request } from '../api'

// not_installed：本机没有连接器需要的命令行工具，需先安装。
export type ConnectorStatus = 'not_installed' | 'login_required' | 'registering' | 'authorizing' | 'connected' | 'error'
export type ConnectorState = { id: string; status: ConnectorStatus; account?: string; action_url?: string; qrcode_url?: string; user_code?: string; expires_at?: string; message?: string; version?: string }
type Text = { zh: string; en: string }
export type ConnectorDefinition = { id: string; name: Text; summary: Text; description: Text; examples: Text[] }

// 连接器目录只在前端展示；后端只负责认证状态。首版只有飞书。
export const connectorCatalog: ConnectorDefinition[] = [{
  id: 'feishu',
  name: { zh: '飞书', en: 'Feishu' },
  summary: { zh: '通过命令行管理飞书/Lark 全产品能力', en: 'Manage everything in Feishu/Lark from the command line' },
  description: {
    zh: '通过飞书官方命令行工具 lark-cli 管理飞书/Lark 全产品能力：即时通讯、邮箱、日历、云文档、电子表格、多维表格（Base）、幻灯片、画板、知识库、云空间、妙记、视频会议、任务、审批、考勤、通讯录等。连接后所有任务都可以直接以你的身份操作飞书。',
    en: 'Use lark-cli, the official Feishu command-line tool, to work across Feishu/Lark: messages, mail, calendar, docs, sheets, Base, slides, whiteboards, wiki, drive, minutes, meetings, tasks, approvals, attendance and contacts. Once connected, every task can act in Feishu on your behalf.',
  },
  examples: [
    { zh: '给我自己发一条飞书消息：今天 18:00 前提交本周周报', en: 'Send me a Feishu message: submit this week’s report before 18:00 today' },
    { zh: '查下周我和张三、李四的飞书日程，找出三人都空闲的 2 小时时段，并创建一个标题为【Q2 规划对齐】的日程，邀请他们俩', en: 'Check next week’s Feishu calendars for me, Alex and Sam, find a 2-hour slot when all three are free, and create an event titled “Q2 planning sync” inviting both of them' },
    { zh: '在飞书多维表格【任务跟踪】里新增一行：标题=Q2 上线评审、负责人=张三、状态=进行中；并按负责人汇总未完成任务数', en: 'Add a row to the “Task tracking” Base: title = Q2 launch review, owner = Alex, status = In progress; then count open tasks per owner' },
    { zh: '把这篇飞书文档整理成 5 条要点摘要：', en: 'Summarize this Feishu doc into 5 key points: ' },
  ],
}]

// 连接状态在插件页和输入框之间共享，任一处连接或解绑后另一处立即更新。
let states: ConnectorState[] = [], loaded = false
const listeners = new Set<() => void>()
function publish(next: ConnectorState[]) { states = next; loaded = true; listeners.forEach(listener => listener()) }
function subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener) } }

export function storeConnector(state: ConnectorState) { publish([...states.filter(item => item.id !== state.id), state]) }
export async function refreshConnectors(signal?: AbortSignal) {
  const value = await request<{ connectors: ConnectorState[] }>('/api/connectors', { signal })
  if (!Array.isArray(value?.connectors)) throw new Error('invalid connector status')
  if (!signal?.aborted) publish(value.connectors)
}
export function useConnectors() {
  const current = useSyncExternalStore(subscribe, () => states)
  useEffect(() => { if (!loaded) void refreshConnectors().catch(() => {}) }, [])
  return current
}

// 安装连接器需要的命令行工具：后端从官方发布页下载本机平台的固定版本并校验。
export const installConnector = (id: string) => request<ConnectorState>(`/api/connectors/${id}/install`, { method: 'POST', body: '{}' })
export const connectConnector = (id: string) => request<ConnectorState>(`/api/connectors/${id}/connect`, { method: 'POST', body: '{}' })
export const disconnectConnector = (id: string) => request<ConnectorState>(`/api/connectors/${id}`, { method: 'DELETE' })
