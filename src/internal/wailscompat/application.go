// Package wailscompat 是 Windows 7 LTS 分支的 Wails v3 兼容层。
// 它让现有 Service/业务代码保持可编译，同时用 Electron + HTTP/WebSocket 传输
// 替换 Wails 运行时。
package wailscompat

import (
	"errors"
	"sync"
)

// Options 仅为源码兼容保留；Win7 运行时忽略其内容。
type Options struct{}

// ServiceOptions 仅为源码兼容保留。
type ServiceOptions struct{}

// Service 仅为源码兼容保留。
type Service struct {
	Value any
}

// NewService 仅为源码兼容包装一个服务值。
func NewService(value any) Service { return Service{Value: value} }

// SecondInstanceData 仅为源码兼容保留。
type SecondInstanceData struct {
	Args []string
}

// App 是 Win7 运行时中替代 Wails Application 的对象。
type App struct {
	Event  *Event
	Dialog *Dialog
	Window *WindowManager
}

var (
	defaultMu  sync.RWMutex
	defaultApp *App
)

// New 创建兼容层使用的单例应用对象。
func New(_ Options) *App {
	app := &App{
		Event:  &Event{},
		Dialog: &Dialog{},
		Window: &WindowManager{windows: make(map[string]*WebviewWindow)},
	}
	defaultMu.Lock()
	defaultApp = app
	defaultMu.Unlock()
	return app
}

// Get 返回进程级应用对象。
func Get() *App {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultApp
}

// ==================== Event ====================

// EventSink 接收事件；Win7 HTTP 服务会把事件推送给 WebSocket 客户端。
type EventSink func(name string, data any)

var (
	eventMu   sync.RWMutex
	eventSink EventSink
)

// SetEventSink 注入 App.Event.Emit 使用的传输实现。
func SetEventSink(sink EventSink) {
	eventMu.Lock()
	eventSink = sink
	eventMu.Unlock()
}

// Event 是本项目使用的 Wails 事件 API 子集。
type Event struct{}

// Emit 向当前事件接收器广播事件。
func (e *Event) Emit(name string, data ...any) {
	eventMu.RLock()
	sink := eventSink
	eventMu.RUnlock()
	if sink == nil {
		return
	}
	var payload any
	if len(data) == 1 {
		payload = data[0]
	} else if len(data) > 1 {
		payload = data
	}
	sink(name, payload)
}

// ==================== Dialog ====================

// DialogFilter 描述一个文件对话框过滤器。
type DialogFilter struct {
	Description string `json:"description"`
	Pattern     string `json:"pattern"`
}

// DialogRequest 是与传输无关的原生对话框描述。
type DialogRequest struct {
	Kind             string // open / save
	Title            string
	DefaultName      string
	Filters          []DialogFilter
	AllowFiles       bool
	AllowDirectories bool
	Multiple         bool
}

// DialogHandler 由 Win7 运行时实现（Electron IPC 桥）。
// 返回空路径表示用户取消。
type DialogHandler func(req DialogRequest) ([]string, error)

var (
	dialogMu      sync.RWMutex
	dialogHandler DialogHandler
)

// SetDialogHandler 注入原生对话框实现。
func SetDialogHandler(handler DialogHandler) {
	dialogMu.Lock()
	dialogHandler = handler
	dialogMu.Unlock()
}

// Dialog 是本项目使用的 Wails 对话框 API 子集。
type Dialog struct{}

// SaveFileDialogOptions 对齐 Service 使用的 Wails 保存对话框参数。
type SaveFileDialogOptions struct {
	Title    string
	Filename string
}

// OpenFile 创建打开文件对话框构建器。
func (d *Dialog) OpenFile() *OpenFileDialog {
	return &OpenFileDialog{allowFiles: true}
}

// SaveFile 创建保存文件对话框构建器。
func (d *Dialog) SaveFile() *SaveFileDialog {
	return &SaveFileDialog{allowFiles: true}
}

// OpenFileDialog 是链式打开文件对话框构建器。
type OpenFileDialog struct {
	title            string
	filters          []DialogFilter
	allowFiles       bool
	allowDirectories bool
	multiple         bool
}

// SetTitle 设置对话框标题。
func (d *OpenFileDialog) SetTitle(title string) *OpenFileDialog {
	d.title = title
	return d
}

// AddFilter 追加文件过滤器。
func (d *OpenFileDialog) AddFilter(description, pattern string) *OpenFileDialog {
	d.filters = append(d.filters, DialogFilter{Description: description, Pattern: pattern})
	return d
}

// CanChooseDirectories 控制是否允许选择目录。
func (d *OpenFileDialog) CanChooseDirectories(v bool) *OpenFileDialog {
	d.allowDirectories = v
	return d
}

// CanChooseFiles 控制是否允许选择文件。
func (d *OpenFileDialog) CanChooseFiles(v bool) *OpenFileDialog {
	d.allowFiles = v
	return d
}

// PromptForSingleSelection 显示对话框并返回单个路径。
func (d *OpenFileDialog) PromptForSingleSelection() (string, error) {
	paths, err := runDialog(DialogRequest{
		Kind:             "open",
		Title:            d.title,
		Filters:          d.filters,
		AllowFiles:       d.allowFiles,
		AllowDirectories: d.allowDirectories,
		Multiple:         false,
	})
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", errors.New("cancelled by user")
	}
	return paths[0], nil
}

// PromptForMultipleSelection 显示对话框并返回全部选中路径。
func (d *OpenFileDialog) PromptForMultipleSelection() ([]string, error) {
	d.multiple = true
	paths, err := runDialog(DialogRequest{
		Kind:             "open",
		Title:            d.title,
		Filters:          d.filters,
		AllowFiles:       d.allowFiles,
		AllowDirectories: d.allowDirectories,
		Multiple:         true,
	})
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, errors.New("cancelled by user")
	}
	return paths, nil
}

// SaveFileDialog 是链式保存文件对话框构建器。
type SaveFileDialog struct {
	title       string
	defaultName string
	filters     []DialogFilter
	allowFiles  bool
}

// SetOptions 设置保存对话框标题与默认文件名。
func (d *SaveFileDialog) SetOptions(options *SaveFileDialogOptions) *SaveFileDialog {
	if options != nil {
		d.title = options.Title
		d.defaultName = options.Filename
	}
	return d
}

// AddFilter 追加文件过滤器。
func (d *SaveFileDialog) AddFilter(description, pattern string) *SaveFileDialog {
	d.filters = append(d.filters, DialogFilter{Description: description, Pattern: pattern})
	return d
}

// PromptForSingleSelection 显示保存对话框并返回单个路径。
func (d *SaveFileDialog) PromptForSingleSelection() (string, error) {
	paths, err := runDialog(DialogRequest{
		Kind:        "save",
		Title:       d.title,
		DefaultName: d.defaultName,
		Filters:     d.filters,
		AllowFiles:  d.allowFiles,
	})
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", errors.New("cancelled by user")
	}
	return paths[0], nil
}

func runDialog(req DialogRequest) ([]string, error) {
	dialogMu.RLock()
	handler := dialogHandler
	dialogMu.RUnlock()
	if handler == nil {
		return nil, errors.New("对话框服务未初始化")
	}
	return handler(req)
}

// ==================== Window ====================

// RGB 是 Service 使用的窗口背景色类型。
type RGB struct {
	R, G, B uint8
}

// NewRGB 创建 RGB 颜色。
func NewRGB(r, g, b uint8) *RGB { return &RGB{R: r, G: g, B: b} }

// WindowState 是 Wails 窗口状态枚举子集。
type WindowState int

// WindowStateMaximised 仅为保持 Service 代码可编译。
const WindowStateMaximised WindowState = 1

// WebviewWindowOptions 对齐 Service 使用的 Wails 窗口参数。
type WebviewWindowOptions struct {
	Name             string
	Title            string
	Width            int
	Height           int
	MinWidth         int
	MinHeight        int
	BackgroundColour *RGB
	URL              string
	StartState       WindowState
}

// WindowOpenHandler 由 Win7 运行时实现（Electron IPC 桥）。
type WindowOpenHandler func(options WebviewWindowOptions)

var (
	windowMu     sync.RWMutex
	windowOpener WindowOpenHandler
)

// SetWindowOpenHandler 注入原生窗口打开实现。
func SetWindowOpenHandler(handler WindowOpenHandler) {
	windowMu.Lock()
	windowOpener = handler
	windowMu.Unlock()
}

// WindowManager 跟踪逻辑窗口，并把创建动作委托给运行时。
type WindowManager struct {
	mu      sync.Mutex
	windows map[string]*WebviewWindow
}

// WebviewWindow 是逻辑窗口句柄。
type WebviewWindow struct {
	options WebviewWindowOptions
}

// GetByName 返回已存在的逻辑窗口。
func (m *WindowManager) GetByName(name string) (*WebviewWindow, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.windows[name]
	return w, ok
}

// NewWithOptions 创建逻辑窗口并请求运行时打开。
func (m *WindowManager) NewWithOptions(options WebviewWindowOptions) *WebviewWindow {
	w := &WebviewWindow{options: options}
	if options.Name != "" {
		m.mu.Lock()
		m.windows[options.Name] = w
		m.mu.Unlock()
	}

	windowMu.RLock()
	opener := windowOpener
	windowMu.RUnlock()
	if opener != nil {
		opener(options)
	}
	return w
}

// CloseWindow 在 Electron 窗口关闭后移除对应逻辑窗口。
func CloseWindow(name string) {
	app := Get()
	if app == nil || app.Window == nil || name == "" {
		return
	}
	app.Window.mu.Lock()
	delete(app.Window.windows, name)
	app.Window.mu.Unlock()
}

// Show 为空实现：Electron 运行时已显示窗口。
func (w *WebviewWindow) Show() {}

// Focus 为空实现：焦点由 Electron 运行时管理。
func (w *WebviewWindow) Focus() {}
