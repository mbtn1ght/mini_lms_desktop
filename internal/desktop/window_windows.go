//go:build windows && amd64

// Package desktop hosts Mini-LMS in a native Win32 window with WebView2.
package desktop

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	windowSize    = 0x0005
	windowMove    = 0x0003
	windowClose   = 0x0010
	windowDestroy = 0x0002
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	registerClass    = user32.NewProc("RegisterClassExW")
	unregisterClass  = user32.NewProc("UnregisterClassW")
	createWindow     = user32.NewProc("CreateWindowExW")
	defaultProcedure = user32.NewProc("DefWindowProcW")
	destroyWindow    = user32.NewProc("DestroyWindow")
	showWindow       = user32.NewProc("ShowWindow")
	updateWindow     = user32.NewProc("UpdateWindow")
	postMessage      = user32.NewProc("PostMessageW")
	postQuit         = user32.NewProc("PostQuitMessage")
	getMessage       = user32.NewProc("GetMessageW")
	translate        = user32.NewProc("TranslateMessage")
	dispatch         = user32.NewProc("DispatchMessageW")
	clientRect       = user32.NewProc("GetClientRect")
	loadCursor       = user32.NewProc("LoadCursorW")
	loadIcon         = user32.NewProc("LoadIconW")
	dialog           = user32.NewProc("MessageBoxW")
	dpiAware         = user32.NewProc("SetProcessDPIAware")
	getModule        = kernel32.NewProc("GetModuleHandleW")
)

type point struct{ x, y int32 }
type bounds struct{ left, top, right, bottom int32 }

type message struct {
	hwnd         uintptr
	message      uint32
	wParam       uintptr
	lParam       uintptr
	time         uint32
	point        point
	privateField uint32
}

type windowClass struct {
	size, style                   uint32
	proc                          uintptr
	classExtra, windowExtra       int32
	instance, icon, cursor, brush uintptr
	menuName, className           *uint16
	smallIcon                     uintptr
}

type window struct {
	hwnd                 uintptr
	home                 string
	controller, web      *comObject
	environmentDone      *comHandler
	controllerDone       *comHandler
	navigation, popup    *comHandler
	navigationToken      int64
	popupToken           int64
	navigationRegistered bool
	popupRegistered      bool
	closing              bool
	err                  error
}

var active *window
var callback = syscall.NewCallback(windowProcedure)

func Open(home string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dpiAware.Call()
	const apartmentThreaded = 0x2
	result, _, _ := coInitialize.Call(0, apartmentThreaded)
	if err := hrError("Не удалось подготовить окно Windows", result); err != nil {
		return err
	}
	defer coUninitialize.Call()

	instance, _, _ := getModule.Call(0)
	cursor, _, _ := loadCursor.Call(0, 32512) // IDC_ARROW
	icon, _, _ := loadIcon.Call(0, 32512)     // IDI_APPLICATION
	className := wide("MiniLMSDesktopWindow")
	class := windowClass{
		size: uint32(unsafe.Sizeof(windowClass{})), proc: callback,
		instance: instance, icon: icon, smallIcon: icon, cursor: cursor,
		brush: 16, className: className, // COLOR_BTNFACE + 1
	}
	atom, _, lastError := registerClass.Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		return fmt.Errorf("Не удалось зарегистрировать окно: %w", lastError)
	}
	defer unregisterClass.Call(uintptr(unsafe.Pointer(className)), instance)

	w := &window{home: home}
	active = w
	defer func() { active = nil }()

	const style = 0x00cf0000 | 0x02000000 // WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN
	const defaultPosition = 0x80000000
	title := wide("LMS")
	w.hwnd, _, lastError = createWindow.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), style,
		defaultPosition, defaultPosition, 1100, 780, 0, 0, instance, 0,
	)
	if w.hwnd == 0 {
		return fmt.Errorf("Не удалось создать окно: %w", lastError)
	}
	defer func() {
		w.closeWebView()
		if w.hwnd != 0 {
			destroyWindow.Call(w.hwnd)
		}
	}()
	showWindow.Call(w.hwnd, 5) // SW_SHOW
	updateWindow.Call(w.hwnd)
	if err := w.startWebView(); err != nil {
		return err
	}

	var msg message
	for {
		result, _, lastError := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(result) {
		case -1:
			return fmt.Errorf("Не удалось обработать сообщение окна: %w", lastError)
		case 0:
			return w.err
		}
		translate.Call(uintptr(unsafe.Pointer(&msg)))
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (w *window) resize() {
	if w.controller == nil {
		return
	}
	var area bounds
	clientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&area)))
	w.controller.invoke(controllerSetBounds, uintptr(unsafe.Pointer(&area)))
}

func (w *window) fail(err error) {
	w.err = err
	postMessage.Call(w.hwnd, windowClose, 0, 0)
}

func windowProcedure(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	w := active
	if w != nil {
		switch message {
		case windowSize:
			w.resize()
		case windowMove:
			if w.controller != nil {
				w.controller.invoke(controllerNotifyMove)
			}
		case windowClose:
			w.closeWebView()
			destroyWindow.Call(hwnd)
			return 0
		case windowDestroy:
			w.hwnd = 0
			postQuit.Call(0)
			return 0
		}
	}
	result, _, _ := defaultProcedure.Call(hwnd, uintptr(message), wParam, lParam)
	return result
}

func wide(value string) *uint16 {
	text, _ := syscall.UTF16PtrFromString(value)
	return text
}

func Alert(title, message string) {
	heading, text := wide(title), wide(message)
	dialog.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(heading)), 0x10)
}
