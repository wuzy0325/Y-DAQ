const { app, BrowserWindow, dialog, ipcMain, shell } = require('electron')
const { spawn } = require('node:child_process')
const http = require('node:http')
const path = require('node:path')

const BACKEND_PORT = 18181
const BACKEND_ORIGIN = `http://127.0.0.1:${BACKEND_PORT}`
let backendProcess = null
let mainWindow = null
let isQuitting = false
const childWindows = new Map()

function backendPath() {
  if (app.isPackaged) {
    return path.join(process.resourcesPath, 'backend', 'yx-daq-backend.exe')
  }
  return path.join(__dirname, 'backend', 'yx-daq-backend.exe')
}

function startBackend() {
  const exePath = backendPath()
  backendProcess = spawn(exePath, [], {
    cwd: path.dirname(exePath),
    windowsHide: true,
    stdio: 'ignore',
  })
  backendProcess.once('error', error => {
    dialog.showErrorBox('YX-DAQ 后端启动失败', error.message)
    app.quit()
  })
  backendProcess.once('exit', code => {
    backendProcess = null
    if (!isQuitting && code !== 0) {
      dialog.showErrorBox('YX-DAQ 后端异常退出', `退出代码: ${code}`)
      app.quit()
    }
  })
}

function waitForBackend(timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs
  return new Promise((resolve, reject) => {
    const probe = () => {
      const request = http.get(`${BACKEND_ORIGIN}/api/health`, response => {
        response.resume()
        if (response.statusCode === 200) {
          resolve()
          return
        }
        retry()
      })
      request.setTimeout(1000, () => request.destroy())
      request.on('error', retry)
    }
    const retry = () => {
      if (Date.now() >= deadline) {
        reject(new Error('20 秒内未能连接后端服务'))
        return
      }
      setTimeout(probe, 300)
    }
    probe()
  })
}

function createMainWindow() {
  mainWindow = new BrowserWindow({
    title: 'YX-DAQ 数据采集系统',
    width: 1440,
    height: 900,
    minWidth: 1280,
    minHeight: 720,
    show: false,
    backgroundColor: '#0a0a1a',
    webPreferences: {
      preload: path.join(__dirname, 'preload.cjs'),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  })
  mainWindow.removeMenu()
  mainWindow.once('ready-to-show', () => {
    mainWindow.maximize()
    mainWindow.show()
  })
  mainWindow.loadURL(BACKEND_ORIGIN)

  mainWindow.webContents.setWindowOpenHandler(({ url }) => {
    openChildWindow({ url, title: 'YX-DAQ', width: 1400, height: 960 })
    return { action: 'deny' }
  })

  mainWindow.on('close', async event => {
    if (isQuitting) return
    event.preventDefault()
    const result = await dialog.showMessageBox(mainWindow, {
      type: 'question',
      title: '退出确认',
      message: '确定要退出 YX-DAQ 数据采集系统吗？',
      buttons: ['退出', '取消'],
      defaultId: 1,
      cancelId: 1,
      noLink: true,
    })
    if (result.response !== 0) return
    isQuitting = true
    for (const win of childWindows.values()) {
      if (!win.isDestroyed()) win.destroy()
    }
    mainWindow.destroy()
    app.quit()
  })
}

function openChildWindow(options) {
  const url = options.url && options.url.startsWith('http') ? options.url : `${BACKEND_ORIGIN}${options.url || '/'}`
  const key = options.name || url
  const existing = childWindows.get(key)
  if (existing && !existing.isDestroyed()) {
    existing.focus()
    return existing
  }
  const win = new BrowserWindow({
    title: options.title || 'YX-DAQ',
    width: options.width || 1400,
    height: options.height || 960,
    minWidth: options.minWidth || 1000,
    minHeight: options.minHeight || 700,
    backgroundColor: '#0a0a1a',
    webPreferences: {
      preload: path.join(__dirname, 'preload.cjs'),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  })
  win.removeMenu()
  win.loadURL(url)
  win.on('closed', () => childWindows.delete(key))
  childWindows.set(key, win)
  return win
}

ipcMain.handle('dialog:open', async (_event, options) => {
  const result = await dialog.showOpenDialog(mainWindow, {
    title: options.title,
    filters: options.filters,
    properties: options.properties,
  })
  return { canceled: result.canceled, filePaths: result.filePaths }
})

ipcMain.handle('dialog:save', async (_event, options) => {
  let defaultPath = options.defaultPath
  if (defaultPath && !path.isAbsolute(defaultPath)) {
    defaultPath = path.join(app.getPath('documents'), defaultPath)
  }
  const result = await dialog.showSaveDialog(mainWindow, {
    title: options.title,
    defaultPath,
    filters: options.filters,
  })
  return { canceled: result.canceled, filePath: result.filePath }
})

ipcMain.handle('window:open', async (_event, options) => {
  openChildWindow(options || {})
})

app.whenReady().then(async () => {
  const gotLock = app.requestSingleInstanceLock()
  if (!gotLock) {
    app.quit()
    return
  }
  app.on('second-instance', () => {
    if (mainWindow) {
      if (mainWindow.isMinimized()) mainWindow.restore()
      mainWindow.focus()
    }
  })

  startBackend()
  try {
    await waitForBackend()
    createMainWindow()
  } catch (error) {
    dialog.showErrorBox('YX-DAQ 启动失败', error.message)
    app.quit()
  }
})

app.on('window-all-closed', () => app.quit())

app.on('before-quit', () => {
  isQuitting = true
  if (backendProcess) {
    backendProcess.kill()
    backendProcess = null
  }
})
