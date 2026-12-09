// Windows 7 LTS 分支的 Wails Runtime 兼容层。
// 绑定文件仍然调用 Call.ByID / Create / Events，这里把它们转到本地 HTTP RPC + WebSocket。
import { rpcMap } from './rpcMap'

type EventHandler = (event: { data: any }) => void

interface DialogFilterWire {
  description: string
  pattern: string
}

interface DialogOpenRequest {
  id: string
  kind: 'open' | 'save'
  title: string
  defaultName: string
  filters: DialogFilterWire[]
  allowFiles: boolean
  allowDirectories: boolean
  multiple: boolean
}

interface DialogResponse {
  id: string
  paths: string[]
  canceled: boolean
  error?: string
}

const clientId = typeof crypto !== 'undefined' && crypto.randomUUID
  ? crypto.randomUUID()
  : `win-${Date.now()}-${Math.random()}`
const clientHeaders = { 'X-YX-Client': clientId }
const subscribers = new Map<string, Set<EventHandler>>()
let socket: WebSocket | null = null
let lastEventId = 0
let reconnectTimer: ReturnType<typeof setTimeout> | null = null

function ensureSocket(): void {
  if (typeof WebSocket === 'undefined') return
  if (socket && (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING)) return
  const protocol = location.protocol === 'https:' ? 'wss' : 'ws'
  socket = new WebSocket(`${protocol}://${location.host}/api/events?lastEventId=${lastEventId}`)
  socket.onmessage = (event: MessageEvent<string>) => {
    try {
      const envelope = JSON.parse(event.data) as { id?: number; event: string; data: any }
      if (typeof envelope.id === 'number') lastEventId = envelope.id
      handleEvent(envelope.event, envelope.data)
    } catch (error) {
      console.error('WebSocket 消息解析失败:', error)
    }
  }
  socket.onclose = () => {
    socket = null
    if (reconnectTimer) return
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      ensureSocket()
    }, 1500)
  }
  socket.onerror = () => socket?.close()
}

function handleEvent(name: string, data: any): void {
  if (name === 'dialog:open') {
    void handleDialog(data as DialogOpenRequest)
    return
  }
  if (name === 'app:open-window') {
    handleOpenWindow(data as { url: string; title: string; width: number; height: number })
    return
  }
  const handlers = subscribers.get(name)
  if (!handlers) return
  for (const handler of [...handlers]) {
    try {
      handler({ data })
    } catch (error) {
      console.error(`事件处理失败 ${name}:`, error)
    }
  }
}

function toElectronFilters(filters: DialogFilterWire[]) {
  return filters.map(filter => ({
    name: filter.description,
    extensions: filter.pattern
      .split(';')
      .map(pattern => pattern.trim().replace(/^\*\./, '').replace(/^\*$/, '*'))
      .filter(Boolean),
  }))
}

async function handleDialog(request: DialogOpenRequest): Promise<void> {
  let response: DialogResponse = { id: request.id, paths: [], canceled: true }
  try {
    const api = window.electronAPI
    if (!api) throw new Error('Electron 文件对话框桥未注入')
    // 对话框事件会广播给所有窗口；只由当前聚焦窗口弹出，避免多窗口重复弹框。
    if (!(await api.isFocused())) return
    if (request.kind === 'save') {
      const result = await api.showSaveDialog({
        title: request.title,
        defaultPath: request.defaultName || undefined,
        filters: toElectronFilters(request.filters),
      })
      response = {
        id: request.id,
        paths: result.canceled || !result.filePath ? [] : [result.filePath],
        canceled: result.canceled || !result.filePath,
      }
    } else {
      const properties: string[] = []
      if (request.allowDirectories) properties.push('openDirectory')
      if (request.allowFiles) properties.push('openFile')
      if (request.multiple) properties.push('multiSelections')
      if (properties.length === 0) properties.push('openFile')
      const result = await api.showOpenDialog({
        title: request.title,
        filters: toElectronFilters(request.filters),
        properties,
      })
      response = {
        id: request.id,
        paths: result.canceled ? [] : result.filePaths,
        canceled: result.canceled || result.filePaths.length === 0,
      }
    }
  } catch (error) {
    response = { id: request.id, paths: [], canceled: false, error: String(error) }
  }

  try {
    await fetch('/api/dialog/response', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...clientHeaders },
      body: JSON.stringify(response),
    })
  } catch (error) {
    console.error('回传文件对话框结果失败:', error)
  }
}

function handleOpenWindow(options: { url: string; title: string; width: number; height: number }): void {
  if (window.electronAPI) {
    void window.electronAPI.openWindow(options)
    return
  }
  window.open(options.url, '_blank', `width=${options.width},height=${options.height}`)
}

export const Events = {
  On(channel: string, handler: EventHandler): () => void {
    ensureSocket()
    if (!subscribers.has(channel)) subscribers.set(channel, new Set())
    subscribers.get(channel)!.add(handler)
    return () => {
      subscribers.get(channel)?.delete(handler)
    }
  },
  Off(channel: string): void {
    subscribers.delete(channel)
  },
}

export const Call = {
  ByID(id: number, ...args: any[]): Promise<any> {
    const target = rpcMap[id]
    if (!target) {
      return Promise.reject(new Error(`未知的 Wails 绑定方法 ID: ${id}`))
    }
    return fetch('/api/rpc', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...clientHeaders },
      body: JSON.stringify({ service: target.service, method: target.method, args }),
    }).then(async response => {
      let body: any
      try {
        body = await response.json()
      } catch {
        throw new Error(`RPC ${target.service}.${target.method} 返回了非 JSON 响应`)
      }
      if (!response.ok || body.ok === false) {
        throw new Error(body.error || `RPC ${target.service}.${target.method} 失败`)
      }
      return body.data
    })
  },
}

export type CancellablePromise<T> = Promise<T>

export const Create = {
  Array: (create: (value: any) => any) => (value: any) => Array.isArray(value) ? value.map(create) : value,
  Nullable: (create: (value: any) => any) => (value: any) => value == null ? null : create(value),
  Any: (value: any) => value,
  Events: (value: any) => value,
}
