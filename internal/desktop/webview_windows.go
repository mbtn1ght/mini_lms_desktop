//go:build windows && amd64

package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	ole32          = syscall.NewLazyDLL("ole32.dll")
	coInitialize   = ole32.NewProc("CoInitializeEx")
	coUninitialize = ole32.NewProc("CoUninitialize")
	coFree         = ole32.NewProc("CoTaskMemFree")
	textLength     = syscall.NewLazyDLL("kernel32.dll").NewProc("lstrlenW")
)

// These are method slots on the public, versioned WebView2 COM interfaces.
const (
	comAddRef  = 1
	comRelease = 2

	envCreateController  = 3
	controllerSetVisible = 4
	controllerSetBounds  = 6
	controllerNotifyMove = 23
	controllerClose      = 24
	controllerGetWebView = 25

	webGetSettings       = 3
	webNavigate          = 5
	webWatchNavigation   = 7
	webUnwatchNavigation = 8
	webWatchWindow       = 44
	webUnwatchWindow     = 45

	settingsSetDevTools    = 12
	settingsSetWebMessages = 6
	eventGetURI            = 3
	navigationCancel       = 8
	newWindowHandled       = 6
)

type comObject struct{ methods *[64]uintptr }

//go:uintptrescapes
func (o *comObject) invoke(slot int, args ...uintptr) uintptr {
	parameters := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	result, _, _ := syscall.SyscallN(o.methods[slot], parameters...)
	runtime.KeepAlive(o)
	return result
}

type guid struct {
	a uint32
	b uint16
	c uint16
	d [8]byte
}

var (
	unknownID        = guid{0, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	envDoneID        = guid{0x4e8a3389, 0xc9d8, 0x4bd2, [8]byte{0xb6, 0xb5, 0x12, 0x4f, 0xee, 0x6c, 0xc1, 0x4d}}
	controllerDoneID = guid{0x6c4819f3, 0xc9b7, 0x4260, [8]byte{0x81, 0x27, 0xc9, 0xf5, 0xbd, 0xe7, 0xf6, 0x8c}}
	navigationID     = guid{0x9adbe429, 0xf36d, 0x432b, [8]byte{0x9d, 0xdc, 0xf8, 0x88, 0x1f, 0xbd, 0x76, 0xe3}}
	newWindowID      = guid{0xd4c185fe, 0xc81c, 0x4989, [8]byte{0x97, 0xaf, 0x2d, 0x3f, 0xa7, 0xab, 0x56, 0x51}}
)

type comHandler struct {
	methods *[4]uintptr
	id      guid
	refs    atomic.Int32
	handle  func(uintptr, *comObject)
}

var callbackMethods = [4]uintptr{
	syscall.NewCallback(func(c *comHandler, id *guid, result **comHandler) uintptr {
		*result = nil
		if *id != unknownID && *id != c.id {
			return 0x80004002 // E_NOINTERFACE
		}
		*result = c
		c.refs.Add(1)
		return 0
	}),
	syscall.NewCallback(func(c *comHandler) uintptr { return uintptr(c.refs.Add(1)) }),
	syscall.NewCallback(func(c *comHandler) uintptr { return uintptr(c.refs.Add(-1)) }),
	syscall.NewCallback(func(c *comHandler, value uintptr, object *comObject) uintptr {
		c.handle(value, object)
		return 0
	}),
}

func newHandler(id guid, handle func(uintptr, *comObject)) *comHandler {
	c := &comHandler{methods: &callbackMethods, id: id, handle: handle}
	c.refs.Store(1)
	return c
}

func hrError(operation string, result uintptr) error {
	if int32(result) < 0 {
		return fmt.Errorf("%s (0x%08X)", operation, uint32(result))
	}
	return nil
}

func loaderProcedure() (*syscall.LazyProc, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	paths := []string{filepath.Join(filepath.Dir(exe), "WebView2Loader.dll")}
	if cwd, err := os.Getwd(); err == nil && strings.HasPrefix(filepath.Base(exe), "minilms") {
		// go run builds a temporary minilms.exe. Use the loader in the source directory.
		paths = append(paths, filepath.Join(cwd, "WebView2Loader.dll"))
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			proc := syscall.NewLazyDLL(path).NewProc("CreateCoreWebView2EnvironmentWithOptions")
			if err := proc.Find(); err == nil {
				return proc, nil
			}
		}
	}
	return nil, fmt.Errorf("Рядом с MiniLMS.exe должен лежать WebView2Loader.dll. Распакуйте весь архив")
}

func (w *window) startWebView() error {
	create, err := loaderProcedure()
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	profile, err := syscall.UTF16PtrFromString(filepath.Join(cache, "MiniLMS", "WebView2"))
	if err != nil {
		return err
	}

	w.environmentDone = newHandler(envDoneID, func(result uintptr, env *comObject) {
		if w.closing {
			return
		}
		if err := hrError("Не удалось запустить Microsoft Edge WebView2 Runtime", result); err != nil {
			w.fail(err)
			return
		}
		result = env.invoke(envCreateController, w.hwnd, uintptr(unsafe.Pointer(w.controllerDone)))
		if err := hrError("Не удалось создать область просмотра", result); err != nil {
			w.fail(err)
		}
	})
	w.controllerDone = newHandler(controllerDoneID, func(result uintptr, controller *comObject) {
		if w.closing {
			return
		}
		if err := hrError("Не удалось открыть окно приложения", result); err != nil {
			w.fail(err)
			return
		}
		controller.invoke(comAddRef)
		w.controller = controller
		if err := w.configureWebView(); err != nil {
			w.fail(err)
		}
	})

	result, _, _ := create.Call(0, uintptr(unsafe.Pointer(profile)), 0, uintptr(unsafe.Pointer(w.environmentDone)))
	return hrError("Не удалось запустить WebView2. Проверьте, что установлен Microsoft Edge WebView2 Runtime", result)
}

func (w *window) configureWebView() error {
	result := w.controller.invoke(controllerGetWebView, uintptr(unsafe.Pointer(&w.web)))
	if err := hrError("Не удалось получить область просмотра", result); err != nil {
		return err
	}
	var settings *comObject
	if result := w.web.invoke(webGetSettings, uintptr(unsafe.Pointer(&settings))); hrError("", result) == nil && settings != nil {
		settings.invoke(settingsSetDevTools, 0)
		settings.invoke(settingsSetWebMessages, 0)
		settings.invoke(comRelease)
	}

	w.navigation = newHandler(navigationID, func(_ uintptr, args *comObject) {
		if !strings.HasPrefix(eventURI(args), w.home) {
			args.invoke(navigationCancel, 1)
		}
	})
	result = w.web.invoke(webWatchNavigation, uintptr(unsafe.Pointer(w.navigation)), uintptr(unsafe.Pointer(&w.navigationToken)))
	if err := hrError("Не удалось ограничить навигацию окном приложения", result); err != nil {
		return err
	}
	w.navigationRegistered = true

	w.popup = newHandler(newWindowID, func(_ uintptr, args *comObject) {
		args.invoke(newWindowHandled, 1)
		if uri := eventURI(args); strings.HasPrefix(uri, w.home) {
			w.navigate(uri)
		}
	})
	result = w.web.invoke(webWatchWindow, uintptr(unsafe.Pointer(w.popup)), uintptr(unsafe.Pointer(&w.popupToken)))
	if err := hrError("Не удалось настроить открытие ссылок", result); err != nil {
		return err
	}
	w.popupRegistered = true

	w.resize()
	w.controller.invoke(controllerSetVisible, 1)
	return w.navigate(w.home)
}

func eventURI(args *comObject) string {
	var value *uint16
	result := args.invoke(eventGetURI, uintptr(unsafe.Pointer(&value)))
	if int32(result) < 0 || value == nil {
		return ""
	}
	defer coFree.Call(uintptr(unsafe.Pointer(value)))
	length, _, _ := textLength.Call(uintptr(unsafe.Pointer(value)))
	return syscall.UTF16ToString(unsafe.Slice(value, int(length)))
}

func (w *window) navigate(url string) error {
	address, err := syscall.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return hrError("Не удалось открыть страницу", w.web.invoke(webNavigate, uintptr(unsafe.Pointer(address))))
}

func (w *window) closeWebView() {
	w.closing = true
	if w.web != nil {
		if w.popupRegistered {
			w.web.invoke(webUnwatchWindow, uintptr(w.popupToken))
		}
		if w.navigationRegistered {
			w.web.invoke(webUnwatchNavigation, uintptr(w.navigationToken))
		}
		w.web.invoke(comRelease)
		w.web = nil
	}
	if w.controller != nil {
		w.controller.invoke(controllerClose)
		w.controller.invoke(comRelease)
		w.controller = nil
	}
}
