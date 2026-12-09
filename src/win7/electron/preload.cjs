const { contextBridge, ipcRenderer } = require('electron')

contextBridge.exposeInMainWorld('electronAPI', {
  showOpenDialog: options => ipcRenderer.invoke('dialog:open', options),
  showSaveDialog: options => ipcRenderer.invoke('dialog:save', options),
  openWindow: options => ipcRenderer.invoke('window:open', options),
  isFocused: () => ipcRenderer.invoke('window:is-focused'),
})
