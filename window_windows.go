// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// This is all that knows about Windows: a window that shows a picture, passes on
// the mouse and the keyboard, and opens the dialogs for files.

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	pRegisterClass    = user32.NewProc("RegisterClassExW")
	pCreateWindow     = user32.NewProc("CreateWindowExW")
	pDefWindowProc    = user32.NewProc("DefWindowProcW")
	pGetMessage       = user32.NewProc("GetMessageW")
	pTranslateMessage = user32.NewProc("TranslateMessage")
	pDispatchMessage  = user32.NewProc("DispatchMessageW")
	pPostMessage      = user32.NewProc("PostMessageW")
	pPostQuit         = user32.NewProc("PostQuitMessage")
	pDestroyWindow    = user32.NewProc("DestroyWindow")
	pShowWindow       = user32.NewProc("ShowWindow")
	pUpdateWindow     = user32.NewProc("UpdateWindow")
	pInvalidate       = user32.NewProc("InvalidateRect")
	pBeginPaint       = user32.NewProc("BeginPaint")
	pEndPaint         = user32.NewProc("EndPaint")
	pGetClientRect    = user32.NewProc("GetClientRect")
	pScreenToClient   = user32.NewProc("ScreenToClient")
	pSetCapture       = user32.NewProc("SetCapture")
	pReleaseCapture   = user32.NewProc("ReleaseCapture")
	pGetKeyState      = user32.NewProc("GetKeyState")
	pLoadCursor       = user32.NewProc("LoadCursorW")
	pLoadIcon         = user32.NewProc("LoadIconW")
	pSetCursor        = user32.NewProc("SetCursor")
	pSetTimer         = user32.NewProc("SetTimer")
	pKillTimer        = user32.NewProc("KillTimer")
	pSetWindowPos     = user32.NewProc("SetWindowPos")
	pMessageBox       = user32.NewProc("MessageBoxW")
	pTrackMouse       = user32.NewProc("TrackMouseEvent")
	pOpenClipboard    = user32.NewProc("OpenClipboard")
	pCloseClipboard   = user32.NewProc("CloseClipboard")
	pEmptyClipboard   = user32.NewProc("EmptyClipboard")
	pGetClipboardData = user32.NewProc("GetClipboardData")
	pSetClipboardData = user32.NewProc("SetClipboardData")
	pFindWindow       = user32.NewProc("FindWindowW")
	pSetForeground    = user32.NewProc("SetForegroundWindow")
	pIsIconic         = user32.NewProc("IsIconic")
	pGetDpiForWindow  = user32.NewProc("GetDpiForWindow")
	pSystemParameters = user32.NewProc("SystemParametersInfoW")
	pSetDIBits        = gdi32.NewProc("SetDIBitsToDevice")
	pGetModuleHandle  = kernel32.NewProc("GetModuleHandleW")
	pGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	pGlobalLock       = kernel32.NewProc("GlobalLock")
	pGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	pGlobalFree       = kernel32.NewProc("GlobalFree")
	pGlobalSize       = kernel32.NewProc("GlobalSize")
	pCreateMutex      = kernel32.NewProc("CreateMutexW")
	pDragAccept       = shell32.NewProc("DragAcceptFiles")
	pDragQuery        = shell32.NewProc("DragQueryFileW")
	pDragFinish       = shell32.NewProc("DragFinish")
	pShellExecute     = shell32.NewProc("ShellExecuteW")
	pItemFromPath     = shell32.NewProc("SHCreateItemFromParsingName")
	pCoInitialize     = ole32.NewProc("CoInitializeEx")
	pCoCreate         = ole32.NewProc("CoCreateInstance")
	pCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
	pDwmSetAttribute  = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmPaint         = 0x000F
	wmClose         = 0x0010
	wmEraseBkgnd    = 0x0014
	wmSetCursor     = 0x0020
	wmGetMinMaxInfo = 0x0024
	wmKeyDown       = 0x0100
	wmChar          = 0x0102
	wmSysKeyDown    = 0x0104
	wmTimer         = 0x0113
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmLButtonDbl    = 0x0203
	wmRButtonDown   = 0x0204
	wmRButtonUp     = 0x0205
	wmMouseWheel    = 0x020A
	wmDropFiles     = 0x0233
	wmMouseLeave    = 0x02A3
	wmDpiChanged    = 0x02E0
	wmWake          = 0x8001
)

type wndClass struct {
	size, style         uint32
	proc                uintptr
	clsExtra, wndExtra  int32
	instance, icon      uintptr
	cursor, background  uintptr
	menuName, className *uint16
	iconSmall           uintptr
}

type point struct{ x, y int32 }
type winRect struct{ left, top, right, bottom int32 }

type message struct {
	hwnd           uintptr
	id             uint32
	wParam, lParam uintptr
	time           uint32
	at             point
	private        uint32
}

type paintStruct struct {
	hdc                uintptr
	erase              int32
	rect               winRect
	restore, incUpdate int32
	reserved           [32]byte
}

type bitmapInfo struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	imageSize     uint32
	xppm, yppm    int32
	used, needed  uint32
	colors        [4]uint32
}

// memory turns an address that Windows gave us into a pointer.
func memory(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func wide(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("")
	}
	return p
}

func fromWide(p uintptr) string {
	if p == 0 {
		return ""
	}
	var s []uint16
	for i := uintptr(0); i < 1<<20; i++ {
		c := *(*uint16)(unsafe.Add(memory(p), 2*i))
		if c == 0 {
			break
		}
		s = append(s, c)
	}
	return string(utf16.Decode(s))
}

type window struct {
	hwnd     uintptr
	g        *Gui
	x, y     int
	held     bool
	right    bool
	moved    bool // The mouse moved, and the picture is not made yet.
	inside   bool // A step is running, and a dialog may be open in it.
	later    bool // Something came during a step.
	high     uint16
	tracking bool
	cursors  [4]uintptr
	light    bool
	dead     bool
	crashes  int
}

var win *window

func messageBox(hwnd uintptr, text string) {
	pMessageBox.Call(hwnd, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("Arc Mod Manager"))), 0x10)
}

func run() {
	runtime.LockOSThread()
	openMeshRenderer = openGLPreview
	defer func() {
		if x := recover(); x != nil {
			messageBox(0, fmt.Sprintf("Arc Mod Manager cannot start: %v\n\nThe details are in %s", x, crash(x)))
			os.Exit(1)
		}
	}()
	class, title := wide("ArcModManagerWindow"), wide("Arc Mod Manager")
	// Two copies would overwrite the changes of each other.
	_, _, e := pCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(wide("ArcModManagerRunning"))))
	if e == syscall.Errno(183) {
		if h, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(class)), 0); h != 0 {
			if i, _, _ := pIsIconic.Call(h); i != 0 {
				pShowWindow.Call(h, 9)
			}
			pSetForeground.Call(h)
			return
		}
	}
	pCoInitialize.Call(0, 2)

	fonts := filepath.Join(os.Getenv("WINDIR"), "Fonts")
	if os.Getenv("WINDIR") == "" {
		fonts = `C:\Windows\Fonts`
	}
	load := func(names ...string) *Font {
		for i := range names {
			names[i] = filepath.Join(fonts, names[i])
		}
		f, err := loadFont(names...)
		if err != nil {
			panic(fmt.Sprintf("%v (%s)", err, strings.Join(names, ", ")))
		}
		return f
	}
	w := &window{}
	win = w
	u := NewUI(w, load("segoeui.ttf", "tahoma.ttf", "arial.ttf", "verdana.ttf"), load("segoeuib.ttf", "tahomabd.ttf", "arialbd.ttf", "segoeui.ttf"),
		load("consola.ttf", "cour.ttf", "lucon.ttf"))
	app := NewApp(configDir())
	w.g = NewGui(app, u, &Player{open: openWave})

	inst, _, _ := pGetModuleHandle.Call(0)
	for i, id := range []uintptr{32512, 32513, 32649, 32644} { // Arrow, text, hand and horizontal resize.
		w.cursors[i], _, _ = pLoadCursor.Call(0, id)
	}
	icon, _, _ := pLoadIcon.Call(inst, 1)
	c := wndClass{style: 0x0008, proc: syscall.NewCallback(windowProc), instance: inst, icon: icon, iconSmall: icon, cursor: w.cursors[0], className: class}
	c.size = uint32(unsafe.Sizeof(c))
	if a, _, err := pRegisterClass.Call(uintptr(unsafe.Pointer(&c))); a == 0 {
		panic(err)
	}
	// As large as the screen allows, up to a comfortable size.
	area := winRect{0, 0, 1280, 720}
	pSystemParameters.Call(0x30, 0, uintptr(unsafe.Pointer(&area)), 0)
	const useDefault = 0x80000000
	h, _, err := pCreateWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0x00CF0000,
		useDefault, useDefault, 1280, 800, 0, 0, inst, 0)
	if h == 0 {
		panic(err)
	}
	w.hwnd = h
	u.k = w.dpi()
	aw, ah := int(area.right-area.left), int(area.bottom-area.top)
	ww, wh := min(u.n(1600), aw*94/100), min(u.n(980), ah*94/100)
	pSetWindowPos.Call(h, 0, uintptr(int(area.left)+(aw-ww)/2), uintptr(int(area.top)+(ah-wh)/2), uintptr(ww), uintptr(wh), 0x14)
	pDragAccept.Call(h, 1)
	w.titleBar(true)
	w.resize()
	pShowWindow.Call(h, 1)
	pUpdateWindow.Call(h)
	if len(os.Args) > 1 && isPackage(os.Args[1]) { // Dropped on the program, or "Open with".
		w.step(Input{Drop: os.Args[1:2]})
	}

	var m message
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	w.g.stopRenderer()
	w.g.player.Pause()
	app.save()
}

func (w *window) dpi() float64 {
	if pGetDpiForWindow.Find() == nil {
		if d, _, _ := pGetDpiForWindow.Call(w.hwnd); d >= 48 {
			return float64(d) / 96
		}
	}
	return 1
}

// titleBar makes the bar of Windows fit to the theme.
func (w *window) titleBar(first bool) {
	if light := w.g.th.Light; first || light != w.light {
		w.light = light
		v := int32(1)
		if light {
			v = 0
		}
		if pDwmSetAttribute.Find() == nil {
			pDwmSetAttribute.Call(w.hwnd, 20, uintptr(unsafe.Pointer(&v)), 4)
		}
	}
}

func (w *window) resize() {
	var r winRect
	pGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	W, H := int(r.right), int(r.bottom)
	if W <= 0 || H <= 0 || w.inside {
		w.later = w.later || w.inside
		return
	}
	if c := w.g.Canvas; c.W != W || c.H != H {
		w.g.Canvas = NewCanvas(W, H)
	}
	w.step(Input{})
}

// step passes something on, and shows the new picture.
func (w *window) step(in Input) {
	if w.inside || w.dead {
		w.later = true
		return
	}
	w.inside, w.moved = true, false
	in.X, in.Y = w.x, w.y
	in.Held = in.Held || w.held
	in.Right = in.Right || w.right
	in.Shift, in.Ctrl = keyDown(0x10), keyDown(0x11) && !keyDown(0x12)
	func() {
		defer func() {
			if x := recover(); x != nil {
				path := crash(x)
				w.g.dialogs, w.g.menu, w.g.panel = nil, nil, nil
				if w.crashes++; w.crashes > 2 {
					w.g.home = true // The page itself cannot be shown.
				}
				w.g.fail(fmt.Errorf("something went wrong: %v. The details are in %s", x, path))
			}
		}()
		if w.g.Step(in) {
			pInvalidate.Call(w.hwnd, 0, 0)
		}
		w.crashes = 0
	}()
	w.inside = false
	if w.dead {
		return
	}
	w.titleBar(false)
	if n := w.g.next; n.IsZero() {
		pKillTimer.Call(w.hwnd, 1)
	} else {
		pSetTimer.Call(w.hwnd, 1, uintptr(max(10, min(60000, time.Until(n).Milliseconds()))), 0)
	}
	if w.later {
		w.later = false
		w.Wake()
	}
}

func keyDown(vk uintptr) bool {
	s, _, _ := pGetKeyState.Call(vk)
	return s&0x8000 != 0
}

var keys = map[uintptr]Key{0x25: KeyLeft, 0x26: KeyUp, 0x27: KeyRight, 0x28: KeyDown, 0x24: KeyHome, 0x23: KeyEnd, 0x21: KeyPageUp,
	0x22: KeyPageDown, 0x0D: KeyEnter, 0x1B: KeyEscape, 0x09: KeyTab, 0x08: KeyBack, 0x2E: KeyDelete}

func windowProc(hwnd, id, wParam, lParam uintptr) uintptr {
	w := win
	if w == nil || w.hwnd == 0 {
		r, _, _ := pDefWindowProc.Call(hwnd, id, wParam, lParam)
		return r
	}
	place := func() { w.x, w.y = int(int16(lParam)), int(int16(lParam>>16)) }
	switch id {
	case wmPaint:
		if w.moved && !w.inside {
			w.step(Input{})
		}
		var ps paintStruct
		dc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if c := w.g.Canvas; len(c.Pix) > 0 {
			b := bitmapInfo{size: 40, width: int32(c.W), height: -int32(c.H), planes: 1, bits: 32}
			pSetDIBits.Call(dc, 0, 0, uintptr(c.W), uintptr(c.H), 0, 0, 0, uintptr(c.H),
				uintptr(unsafe.Pointer(&c.Pix[0])), uintptr(unsafe.Pointer(&b)), 0)
		}
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		if wParam != 1 { // Not when it goes to the task bar.
			w.resize()
		}
		return 0
	case wmDpiChanged:
		w.g.k = float64(wParam&0xffff) / 96
		r := *(*winRect)(memory(lParam))
		pSetWindowPos.Call(hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0x14)
		w.resize()
		return 0
	case wmGetMinMaxInfo:
		p := (*point)(unsafe.Add(memory(lParam), 24))
		p.x, p.y = int32(w.g.n(1000)), int32(w.g.n(600))
		return 0
	case wmMouseMove:
		place()
		w.held, w.right = wParam&3 != 0, wParam&3 == 2
		if !w.tracking {
			w.tracking = true
			t := struct {
				size, flags uint32
				hwnd        uintptr
				hover       uint32
			}{0, 2, hwnd, 0}
			t.size = uint32(unsafe.Sizeof(t))
			pTrackMouse.Call(uintptr(unsafe.Pointer(&t)))
		}
		// The picture is made when Windows has nothing else to do.
		w.moved = true
		pInvalidate.Call(hwnd, 0, 0)
		return 0
	case wmMouseLeave:
		w.tracking = false
		w.x, w.y = -10000, -10000
		w.step(Input{})
		return 0
	case wmLButtonDown, wmLButtonDbl, wmRButtonDown:
		place()
		pSetCapture.Call(hwnd)
		w.held, w.right = true, id == wmRButtonDown
		w.step(Input{Down: true, Double: id == wmLButtonDbl})
		return 0
	case wmLButtonUp, wmRButtonUp:
		place()
		w.held = false
		w.step(Input{Up: true, Right: id == wmRButtonUp})
		w.right = false
		pReleaseCapture.Call()
		return 0
	case wmMouseWheel:
		p := point{int32(int16(lParam)), int32(int16(lParam >> 16))}
		pScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&p)))
		w.x, w.y = int(p.x), int(p.y)
		w.step(Input{Wheel: float64(int16(wParam>>16)) / 120})
		return 0
	case wmKeyDown:
		if k, ok := keys[wParam]; ok {
			w.step(Input{Key: k})
			return 0
		}
		// Ctrl with Alt is the key for special characters on some keyboards.
		if wParam >= 'A' && wParam <= 'Z' && keyDown(0x11) && !keyDown(0x12) {
			w.step(Input{Key: KeyLetter, Text: strings.ToLower(string(rune(wParam)))})
			return 0
		}
	case wmChar:
		c := uint16(wParam)
		switch {
		case utf16.IsSurrogate(rune(c)) && c < 0xDC00:
			w.high = c
		case utf16.IsSurrogate(rune(c)):
			w.step(Input{Text: string(utf16.DecodeRune(rune(w.high), rune(c)))})
		case c >= 32 && c != 127:
			w.step(Input{Text: string(rune(c))})
		}
		return 0
	case wmSetCursor:
		if lParam&0xffff == 1 {
			pSetCursor.Call(w.cursors[w.g.cursor])
			return 1
		}
	case wmTimer:
		pKillTimer.Call(hwnd, 1)
		w.step(Input{})
		return 0
	case wmWake:
		if w.g.Canvas.W <= 1 {
			w.resize()
		}
		var r winRect
		pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		if int(r.right) != w.g.Canvas.W || int(r.bottom) != w.g.Canvas.H {
			w.resize()
		} else {
			w.step(Input{})
		}
		return 0
	case wmDropFiles:
		var l []string
		n, _, _ := pDragQuery.Call(wParam, 0xFFFFFFFF, 0, 0)
		for i := uintptr(0); i < n; i++ {
			c, _, _ := pDragQuery.Call(wParam, i, 0, 0)
			b := make([]uint16, c+1)
			pDragQuery.Call(wParam, i, uintptr(unsafe.Pointer(&b[0])), c+1)
			l = append(l, syscall.UTF16ToString(b))
		}
		pDragFinish.Call(wParam)
		w.step(Input{Drop: l})
		return 0
	case wmClose:
		if !w.inside {
			w.g.Close(func() { w.dead = true; pDestroyWindow.Call(hwnd) })
			w.step(Input{})
		}
		return 0
	case wmDestroy:
		w.dead = true
		pPostQuit.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, id, wParam, lParam)
	return r
}

// ---- What the interface asks for -------------------------------------------------------------

func (w *window) Wake() { pPostMessage.Call(w.hwnd, wmWake, 0, 0) }

func (w *window) openClipboard() bool {
	for i := 0; i < 10; i++ {
		if r, _, _ := pOpenClipboard.Call(w.hwnd); r != 0 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func (w *window) Clipboard() string {
	if !w.openClipboard() {
		return ""
	}
	defer pCloseClipboard.Call()
	h, _, _ := pGetClipboardData.Call(13)
	if h == 0 {
		return ""
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer pGlobalUnlock.Call(h)
	n, _, _ := pGlobalSize.Call(h)
	s := append([]uint16(nil), unsafe.Slice((*uint16)(memory(p)), n/2)...)
	return syscall.UTF16ToString(s)
}

func (w *window) SetClipboard(s string) {
	b := append(utf16.Encode([]rune(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n"))), 0)
	if !w.openClipboard() {
		return
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	h, _, _ := pGlobalAlloc.Call(2, uintptr(2*len(b)))
	if h == 0 {
		return
	}
	p, _, _ := pGlobalLock.Call(h)
	copy(unsafe.Slice((*uint16)(memory(p)), len(b)), b)
	pGlobalUnlock.Call(h)
	if r, _, _ := pSetClipboardData.Call(13, h); r == 0 {
		pGlobalFree.Call(h)
	}
}

type guid struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

var (
	clsidOpenDialog = guid{0xDC1C5A9C, 0xE88A, 0x4DDE, [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidOpenDialog   = guid{0xD57C7288, 0xD4AD, 0x4768, [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	clsidSaveDialog = guid{0xC0B4E2F3, 0xBA21, 0x4773, [8]byte{0x8D, 0xBA, 0x33, 0x5E, 0xC9, 0x46, 0xEB, 0x8B}}
	iidSaveDialog   = guid{0x84BCCD23, 0x5FDE, 0x4CDB, [8]byte{0xAE, 0xA4, 0xAF, 0x64, 0xB8, 0x3D, 0x78, 0xAB}}
	iidShellItem    = guid{0x43826D1E, 0xE718, 0x42EE, [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

// method calls a function of a COM object by its place in the table.
//
//go:uintptrescapes
func method(obj uintptr, i int, args ...uintptr) uintptr {
	table := *(*uintptr)(memory(obj))
	f := *(*uintptr)(unsafe.Add(memory(table), i*8))
	r, _, _ := syscall.SyscallN(f, append([]uintptr{obj}, args...)...)
	return r
}

func failed(r uintptr) bool { return int32(r) < 0 }

func itemPath(item uintptr) string {
	var p uintptr
	if failed(method(item, 5, 0x80058000, uintptr(unsafe.Pointer(&p)))) {
		return ""
	}
	defer pCoTaskMemFree.Call(p)
	return fromWide(p)
}

// fileDialog shows the dialog of Windows for folders or files.
func (w *window) fileDialog(title, start, pattern string, folder, many bool) []string {
	var d uintptr
	if r, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsidOpenDialog)), 0, 1, uintptr(unsafe.Pointer(&iidOpenDialog)), uintptr(unsafe.Pointer(&d))); failed(r) || d == 0 {
		w.g.fail(errors.New("Windows cannot show its dialog for files"))
		return nil
	}
	defer method(d, 2)
	var opt uint32
	method(d, 10, uintptr(unsafe.Pointer(&opt)))
	opt |= 0x40 | 0x8 // Real files only, and do not change the current folder.
	if folder {
		opt |= 0x20
	}
	if many {
		opt |= 0x200
	}
	method(d, 9, uintptr(opt))
	t := wide(title)
	method(d, 17, uintptr(unsafe.Pointer(t)))
	names := []*uint16{wide("Files that fit"), wide(pattern), wide("All files"), wide("*.*")}
	if pattern != "" {
		method(d, 4, uintptr(len(names)/2), uintptr(unsafe.Pointer(&names[0])))
	}
	startIn(d, start)
	r := method(d, 3, w.hwnd)
	runtime.KeepAlive(names)
	runtime.KeepAlive(t)
	w.held = false
	if failed(r) {
		return nil // It was canceled.
	}
	var out []string
	var list uintptr
	if failed(method(d, 27, uintptr(unsafe.Pointer(&list)))) || list == 0 {
		return nil
	}
	defer method(list, 2)
	var n uint32
	method(list, 7, uintptr(unsafe.Pointer(&n)))
	for i := uint32(0); i < n; i++ {
		var item uintptr
		if !failed(method(list, 8, uintptr(i), uintptr(unsafe.Pointer(&item)))) && item != 0 {
			if p := itemPath(item); p != "" {
				out = append(out, p)
			}
			method(item, 2)
		}
	}
	return out
}

// startIn sets the folder that a dialog shows first.
func startIn(d uintptr, folder string) {
	if folder == "" || !exists(folder) {
		return
	}
	var item uintptr
	s := wide(folder)
	if r, _, _ := pItemFromPath.Call(uintptr(unsafe.Pointer(s)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))); !failed(r) && item != 0 {
		method(d, 12, item)
		method(item, 2)
	}
}

// hidden starts a program without a window of its own.
func hidden(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// SaveFile asks for the name of a new file, which keeps its extension. Windows asks before it replaces a file.
func (w *window) SaveFile(title, folder, name string) string {
	var d uintptr
	if r, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsidSaveDialog)), 0, 1, uintptr(unsafe.Pointer(&iidSaveDialog)), uintptr(unsafe.Pointer(&d))); failed(r) || d == 0 {
		w.g.fail(errors.New("Windows cannot show its dialog for files"))
		return ""
	}
	defer method(d, 2)
	var opt uint32
	method(d, 10, uintptr(unsafe.Pointer(&opt)))
	method(d, 9, uintptr(opt|0x40|0x8|0x2))
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	names := []*uint16{wide("." + ext + " files"), wide("*." + ext)}
	texts := []*uint16{wide(title), wide(name), wide(ext)}
	method(d, 4, 1, uintptr(unsafe.Pointer(&names[0])))
	method(d, 17, uintptr(unsafe.Pointer(texts[0])))
	method(d, 15, uintptr(unsafe.Pointer(texts[1])))
	method(d, 22, uintptr(unsafe.Pointer(texts[2])))
	startIn(d, folder)
	r := method(d, 3, w.hwnd)
	runtime.KeepAlive(names)
	runtime.KeepAlive(texts)
	w.held = false
	if failed(r) {
		return "" // It was canceled.
	}
	var item uintptr
	if failed(method(d, 20, uintptr(unsafe.Pointer(&item)))) || item == 0 {
		return ""
	}
	defer method(item, 2)
	return itemPath(item)
}

func (w *window) PickFolder(title, start string) string {
	if l := w.fileDialog(title, start, "", true, false); len(l) > 0 {
		return l[0]
	}
	return ""
}

func (w *window) PickFiles(title, pattern string, many bool) []string {
	return w.fileDialog(title, "", pattern, false, many)
}

func (w *window) Reveal(path string) error {
	if !exists(path) {
		return errors.New("this file is not there any more")
	}
	verb, file, args := wide("open"), wide("explorer.exe"), wide(`/select,"`+path+`"`)
	if r, _, _ := pShellExecute.Call(w.hwnd, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(args)), 0, 1); r <= 32 {
		return errors.New("the folder cannot be shown")
	}
	return nil
}
