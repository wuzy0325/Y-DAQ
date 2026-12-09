export interface ElectronOpenDialogResult {
  canceled: boolean
  filePaths: string[]
}

export interface ElectronSaveDialogResult {
  canceled: boolean
  filePath?: string
}

export interface ElectronDialogFilter {
  name: string
  extensions: string[]
}

export interface ElectronOpenDialogOptions {
  title?: string
  defaultPath?: string
  filters?: ElectronDialogFilter[]
  properties?: string[]
}

export interface ElectronSaveDialogOptions {
  title?: string
  defaultPath?: string
  filters?: ElectronDialogFilter[]
}

export interface ElectronOpenWindowOptions {
  name?: string
  title?: string
  url: string
  width?: number
  height?: number
  minWidth?: number
  minHeight?: number
}

export interface ElectronAPI {
  showOpenDialog(options: ElectronOpenDialogOptions): Promise<ElectronOpenDialogResult>
  showSaveDialog(options: ElectronSaveDialogOptions): Promise<ElectronSaveDialogResult>
  openWindow(options: ElectronOpenWindowOptions): Promise<void>
  isFocused(): Promise<boolean>
}

declare global {
  interface Window {
    electronAPI?: ElectronAPI
  }
}

export {}
