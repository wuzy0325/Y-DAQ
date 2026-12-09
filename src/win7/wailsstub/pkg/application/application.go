// Package application is a minimal Wails v3 compatibility layer for the
// Windows 7 LTS branch. It keeps the existing service/business code compiling
// while replacing the Wails runtime with an Electron + HTTP/SSE transport.
package application

import (
	"errors"
	"sync"
)

// Options are accepted for source compatibility; the Win7 runtime ignores them.
type Options struct{}

// ServiceOptions are accepted for source compatibility.
type ServiceOptions struct{}

// Service is accepted for source compatibility.
type Service struct {
	Value any
}

// NewService wraps a value for source compatibility.
func NewService(value any) Service { return Service{Value: value} }

// SecondInstanceData is accepted for source compatibility.
type SecondInstanceData struct {
	Args []string
}

// App is the Win7 replacement for the Wails application object.
type App struct {
	Event  *Event
	Dialog *Dialog
	Window *WindowManager
}

var (
	defaultMu  sync.RWMutex
	defaultApp *App
)

// New creates the single application instance used by the compatibility layer.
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

// Get returns the process-wide application instance.
func Get() *App {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultApp
}

// ==================== Event ====================

// EventSink receives emitted events. The Win7 HTTP server publishes them to SSE clients.
type EventSink func(name string, data any)

var (
	eventMu   sync.RWMutex
	eventSink EventSink
)

// SetEventSink installs the transport used by App.Event.Emit.
func SetEventSink(sink EventSink) {
	eventMu.Lock()
	eventSink = sink
	eventMu.Unlock()
}

// Event is the Wails event API subset used by this project.
type Event struct{}

// Emit broadcasts an event to the current sink.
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

// DialogFilter describes one file-dialog filter.
type DialogFilter struct {
	Description string `json:"description"`
	Pattern     string `json:"pattern"`
}

// DialogRequest is the transport-neutral description of a native dialog.
type DialogRequest struct {
	Kind             string // open / save
	Title            string
	DefaultName      string
	Filters          []DialogFilter
	AllowFiles       bool
	AllowDirectories bool
	Multiple         bool
}

// DialogHandler is implemented by the Win7 runtime (Electron IPC bridge).
// An empty result means the user cancelled.
type DialogHandler func(req DialogRequest) ([]string, error)

var (
	dialogMu      sync.RWMutex
	dialogHandler DialogHandler
)

// SetDialogHandler installs the native dialog implementation.
func SetDialogHandler(handler DialogHandler) {
	dialogMu.Lock()
	dialogHandler = handler
	dialogMu.Unlock()
}

// Dialog is the Wails dialog API subset used by this project.
type Dialog struct{}

// SaveFileDialogOptions mirrors the Wails save-dialog options used by services.
type SaveFileDialogOptions struct {
	Title    string
	Filename string
}

// OpenFile starts an open-file dialog builder.
func (d *Dialog) OpenFile() *OpenFileDialog {
	return &OpenFileDialog{allowFiles: true}
}

// SaveFile starts a save-file dialog builder.
func (d *Dialog) SaveFile() *SaveFileDialog {
	return &SaveFileDialog{allowFiles: true}
}

// OpenFileDialog is a fluent open-file dialog builder.
type OpenFileDialog struct {
	title            string
	filters          []DialogFilter
	allowFiles       bool
	allowDirectories bool
	multiple         bool
}

// SetTitle sets the dialog title.
func (d *OpenFileDialog) SetTitle(title string) *OpenFileDialog {
	d.title = title
	return d
}

// AddFilter appends a file filter.
func (d *OpenFileDialog) AddFilter(description, pattern string) *OpenFileDialog {
	d.filters = append(d.filters, DialogFilter{Description: description, Pattern: pattern})
	return d
}

// CanChooseDirectories controls directory selection.
func (d *OpenFileDialog) CanChooseDirectories(v bool) *OpenFileDialog {
	d.allowDirectories = v
	return d
}

// CanChooseFiles controls file selection.
func (d *OpenFileDialog) CanChooseFiles(v bool) *OpenFileDialog {
	d.allowFiles = v
	return d
}

// PromptForSingleSelection shows the dialog and returns one path.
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

// PromptForMultipleSelection shows the dialog and returns all selected paths.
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

// SaveFileDialog is a fluent save-file dialog builder.
type SaveFileDialog struct {
	title       string
	defaultName string
	filters     []DialogFilter
	allowFiles  bool
}

// SetOptions sets the save dialog title/default filename.
func (d *SaveFileDialog) SetOptions(options *SaveFileDialogOptions) *SaveFileDialog {
	if options != nil {
		d.title = options.Title
		d.defaultName = options.Filename
	}
	return d
}

// AddFilter appends a file filter.
func (d *SaveFileDialog) AddFilter(description, pattern string) *SaveFileDialog {
	d.filters = append(d.filters, DialogFilter{Description: description, Pattern: pattern})
	return d
}

// PromptForSingleSelection shows the save dialog and returns one path.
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

// RGB is the window background colour type used by services.
type RGB struct {
	R, G, B uint8
}

// NewRGB creates an RGB colour.
func NewRGB(r, g, b uint8) *RGB { return &RGB{R: r, G: g, B: b} }

// WindowState is the Wails window state enum subset.
type WindowState int

// WindowStateMaximised keeps service code compiling.
const WindowStateMaximised WindowState = 1

// WebviewWindowOptions mirrors the Wails window options used by services.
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

// WindowOpenHandler is implemented by the Win7 runtime (Electron IPC bridge).
type WindowOpenHandler func(options WebviewWindowOptions)

var (
	windowMu     sync.RWMutex
	windowOpener WindowOpenHandler
)

// SetWindowOpenHandler installs the native window opener.
func SetWindowOpenHandler(handler WindowOpenHandler) {
	windowMu.Lock()
	windowOpener = handler
	windowMu.Unlock()
}

// WindowManager tracks logical windows and delegates creation to the runtime.
type WindowManager struct {
	mu      sync.Mutex
	windows map[string]*WebviewWindow
}

// WebviewWindow is a handle to a logical window.
type WebviewWindow struct {
	options WebviewWindowOptions
}

// GetByName returns an existing logical window.
func (m *WindowManager) GetByName(name string) (*WebviewWindow, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.windows[name]
	return w, ok
}

// NewWithOptions creates a logical window and asks the runtime to open it.
func (m *WindowManager) NewWithOptions(options WebviewWindowOptions) *WebviewWindow {
	w := &WebviewWindow{options: options}
	m.mu.Lock()
	m.windows[options.Name] = w
	m.mu.Unlock()

	windowMu.RLock()
	opener := windowOpener
	windowMu.RUnlock()
	if opener != nil {
		opener(options)
	}
	return w
}

// Show is a no-op: the Electron runtime already showed the window.
func (w *WebviewWindow) Show() {}

// Focus is a no-op: the Electron runtime owns focus.
func (w *WebviewWindow) Focus() {}
