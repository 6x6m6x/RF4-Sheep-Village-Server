// StartPanel 是低资源占用的服务器启动器 + 常驻状态窗口。
//
// 双击 exe：隐藏启动 bin/launcher.exe → 探测 6 项状态 → 显示一个
// Win32 GDI 自绘的小窗口（不内嵌浏览器，内存占用极小），配色借用
// 控制中心首页：成功绿 / 失败红 + 状态清单。窗口可关闭（仅隐藏），
// 系统托盘「查看状态」可重新打开。编译为 windowsgui，无黑窗。
package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/getlantern/systray"
	"golang.org/x/sys/windows"
)

const (
	panelAddr   = "127.0.0.1:9500"
	launcherExe = "launcher.exe"
	waitSeconds = 30
	wmRefresh   = 0x0401
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")

	pRegisterClassEx    = user32.NewProc("RegisterClassExW")
	pCreateWindowEx     = user32.NewProc("CreateWindowExW")
	pShowWindow         = user32.NewProc("ShowWindow")
	pUpdateWindow       = user32.NewProc("UpdateWindow")
	pGetMessage         = user32.NewProc("GetMessageW")
	pTranslateMsg       = user32.NewProc("TranslateMessage")
	pDispatchMsg        = user32.NewProc("DispatchMessageW")
	pPostQuitMessage    = user32.NewProc("PostQuitMessage")
	pDefWindowProc      = user32.NewProc("DefWindowProcW")
	pBeginPaint         = user32.NewProc("BeginPaint")
	pEndPaint           = user32.NewProc("EndPaint")
	pGetClientRect      = user32.NewProc("GetClientRect")
	pSetTimer           = user32.NewProc("SetTimer")
	pLoadCursor         = user32.NewProc("LoadCursorW")
	pGetModuleHandle    = kernel32.NewProc("GetModuleHandleW")
	pCreateToolhelpSnap = kernel32.NewProc("CreateToolhelp32Snapshot")
	pProcess32First     = kernel32.NewProc("Process32FirstW")
	pProcess32Next      = kernel32.NewProc("Process32NextW")
	pCloseHandle        = kernel32.NewProc("CloseHandle")
	pInvalidateRect     = user32.NewProc("InvalidateRect")
	pCreateBrush        = gdi32.NewProc("CreateSolidBrush")
	pDeleteObject       = gdi32.NewProc("DeleteObject")
	pFillRect           = gdi32.NewProc("FillRect")
	pSetTextColor       = gdi32.NewProc("SetTextColor")
	pSetBkMode          = gdi32.NewProc("SetBkMode")
	pTextOut            = gdi32.NewProc("TextOutW")
	pCreateFont         = gdi32.NewProc("CreateFontW")
	pSelectObject       = gdi32.NewProc("SelectObject")

	mu         sync.Mutex
	items      []item
	allOK      bool
	windowHwnd windows.Handle
)

type item struct {
	name string
	ok   bool
	info string
}

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

type msgStruct struct {
	hwnd    windows.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	ptX     int32
	ptY     int32
}

type paintStruct struct {
	hdc                                                          windows.Handle
	fErase                                                       int32
	rcLeft, rcTop, rcRight, rcBottom                             int32
	rcRestoreLeft, rcRestoreTop, rcRestoreRight, rcRestoreBottom int32
	fRestore, fIncUpdate                                         int32
	rgbReserved                                                  [32]byte
}

type rect struct{ left, top, right, bottom int32 }

// PROCESSENTRY32W：进程枚举结构（thlpd 用不到，size 必须正确）。
type processEntry32 struct {
	Size                uint32
	CntUsage            uint32
	Th32ProcessID       uint32
	Th32DefaultHeapID   uintptr
	Th32ModuleID        uint32
	CntThreads          uint32
	Th32ParentProcessID uint32
	PriClassBase        int32
	Flags               uint32
	ExeFile             [260]uint16
}

func main() {
	defer func() { _ = recover() }()
	root := exeDir()
	res := startAndProbe(root)
	mu.Lock()
	items, allOK = res.items, res.ok
	mu.Unlock()
	go runWindow()
	systray.Run(onTrayReady, nil)
}

func exeDir() string {
	p, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(p)
}

// startAndProbe 启动 launcher 并等待服务就绪。
func startAndProbe(root string) (r struct {
	items []item
	ok    bool
}) {
	exe := filepath.Join(root, "bin", launcherExe)
	if _, err := os.Stat(exe); err != nil {
		r.items = []item{
			{name: "服务器总览", ok: false, info: "未找到 bin/" + launcherExe},
			{name: "远程服务 9500", ok: false, info: "未启动"},
		}
		return
	}
	cmd := exec.Command(exe, "-panel-addr", "0.0.0.0:9500", "-no-browser")
	cmd.Dir = root
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := cmd.Start(); err != nil {
		r.items = []item{
			{name: "服务器总览", ok: false, info: "启动失败: " + err.Error()},
			{name: "远程服务 9500", ok: false, info: "未启动"},
		}
		return
	}
	go func() { _ = cmd.Wait() }()

	deadline := time.Now().Add(waitSeconds * time.Second)
	for {
		r.items = probe(root)
		r.ok = true
		for _, it := range r.items {
			if !it.ok {
				r.ok = false
				break
			}
		}
		if r.ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	return
}

func probe(root string) []item {
	gs := procRunning("gameserver.exe")
	gw := procRunning("gateway.exe")
	lau := tcpListening(panelAddr)
	remote := tcpListening("0.0.0.0:9500") || lau
	seedFile := fileExists(filepath.Join(root, "bin", "seed.exe"))

	overviewOK := gs.ok && gw.ok && lau
	overviewInfo := "运行中"
	if !overviewOK {
		overviewInfo = "部分服务未就绪"
	}
	lauInfo, remoteInfo, seedInfo := "运行中", "管理面板可访问", "工具就绪（按需运行）"
	if !lau {
		lauInfo = "未运行"
	}
	if !remote {
		remoteInfo = "无法连接 " + panelAddr
	}
	if !seedFile {
		seedInfo = "未找到 seed.exe"
	}
	return []item{
		{name: "服务器总览", ok: overviewOK, info: overviewInfo},
		{name: "gameserver.exe", ok: gs.ok, info: gs.info},
		{name: "gateway.exe", ok: gw.ok, info: gw.info},
		{name: "launcher.exe", ok: lau, info: lauInfo},
		{name: "seed.exe（工具）", ok: seedFile, info: seedInfo},
		{name: "远程服务 9500", ok: remote, info: remoteInfo},
	}
}

type procStat struct {
	ok   bool
	info string
}

// procRunning 用 Windows 进程快照直接枚举，不启动任何子进程
// （tasklist 会在 windowsgui 程序下弹黑窗，绝对不能用）。
func procRunning(name string) procStat {
	const th32csSnapProcess = 0x00000002
	snap, _, _ := pCreateToolhelpSnap.Call(th32csSnapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return procStat{false, "检测失败"}
	}
	defer pCloseHandle.Call(snap)
	var e processEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	r, _, _ := pProcess32First.Call(snap, uintptr(unsafe.Pointer(&e)))
	if r == 0 {
		return procStat{false, "检测失败"}
	}
	for {
		exeName := syscall.UTF16ToString(e.ExeFile[:])
		if strings.EqualFold(exeName, name) {
			return procStat{true, "运行中"}
		}
		r, _, _ = pProcess32Next.Call(snap, uintptr(unsafe.Pointer(&e)))
		if r == 0 {
			break
		}
	}
	return procStat{false, "未运行"}
}

func tcpListening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// ---- Win32 窗口 ----
func runWindow() {
	hInst := windows.Handle(getModuleHandle())
	cls, _ := windows.UTF16PtrFromString("RF4StartPanelClass")
	title, _ := windows.UTF16PtrFromString("RF4 Server - 状态面板")
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		style:         0x0002 | 0x0008,
		lpfnWndProc:   windows.NewCallback(wndProc),
		hInstance:     hInst,
		hCursor:       windows.Handle(cursorArrow()),
		hbrBackground: windows.Handle(5),
		lpszClassName: cls,
	}
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	hw, _, _ := pCreateWindowEx.Call(
		0x00000008, // WS_EX_TOPMOST
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		0x00C00000|0x00080000|0x00040000, // CAPTION|SYSMENU|VISIBLE
		100, 100, 560, 420, 0, 0, uintptr(hInst), 0)
	h := windows.Handle(hw)
	if h == 0 {
		return
	}
	mu.Lock()
	windowHwnd = h
	mu.Unlock()
	pSetTimer.Call(uintptr(h), 1, 2000, 0)
	pUpdateWindow.Call(uintptr(h))

	var m msgStruct
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 {
			break
		}
		pTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
	mu.Lock()
	windowHwnd = 0
	mu.Unlock()
}

func getModuleHandle() uintptr {
	h, _, _ := pGetModuleHandle.Call(0)
	return h
}

func cursorArrow() uintptr {
	h, _, _ := pLoadCursor.Call(0, 32512)
	return h
}

func showWindow(h windows.Handle) {
	pShowWindow.Call(uintptr(h), 9)
	pUpdateWindow.Call(uintptr(h))
}

func wndProc(hwnd windows.Handle, m uint32, wParam, lParam uintptr) uintptr {
	switch m {
	case 0x000F: // WM_PAINT
		paint(hwnd)
		return 0
	case wmRefresh, 0x0113: // 刷新 / WM_TIMER
		it := probe(exeDir())
		ok := true
		for _, x := range it {
			if !x.ok {
				ok = false
			}
		}
		mu.Lock()
		items, allOK = it, ok
		mu.Unlock()
		pInvalidateRect.Call(uintptr(hwnd), 0, 1)
		return 0
	case 0x0010: // WM_CLOSE：仅隐藏
		pShowWindow.Call(uintptr(hwnd), 0)
		return 0
	case 0x0002: // WM_DESTROY
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(uintptr(hwnd), uintptr(m), wParam, lParam)
	return r
}

func paint(hwnd windows.Handle) {
	var ps paintStruct
	pBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
	var rc rect
	pGetClientRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rc)))
	hdc := ps.hdc

	brush, _, _ := pCreateBrush.Call(0x00FFFFFF)
	pFillRect.Call(uintptr(hdc), uintptr(unsafe.Pointer(&rc)), brush)
	pDeleteObject.Call(brush)

	mu.Lock()
	it, ok := items, allOK
	mu.Unlock()

	// hero 条：成功绿 / 失败红（控制中心首页配色）
	heroColor := colorRef(16, 185, 129) // #10b981
	if !ok {
		heroColor = colorRef(239, 68, 68) // #ef4444
	}
	hb, _, _ := pCreateBrush.Call(heroColor)
	hero := rect{0, 0, rc.right, 96}
	pFillRect.Call(uintptr(hdc), uintptr(unsafe.Pointer(&hero)), hb)
	pDeleteObject.Call(hb)

	font, _, _ := pCreateFont.Call(
		18, 0, 0, 0, 700, 0, 0, 0, 0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(mustUTF16("Microsoft YaHei UI"))))
	old, _, _ := pSelectObject.Call(uintptr(hdc), font)
	defer pSelectObject.Call(uintptr(hdc), old)
	defer pDeleteObject.Call(font)

	pSetTextColor.Call(uintptr(hdc), uintptr(0x00FFFFFF))
	pSetBkMode.Call(uintptr(hdc), 1)
	title := "服务器启动成功"
	if !ok {
		title = "服务器启动失败（部分项未就绪）"
	}
	textOut(hdc, 24, 20, title)
	textOut(hdc, 24, 58, "关闭窗口不影响服务器运行 · 托盘「查看状态」可重新打开")

	y := int32(120)
	for _, row := range it {
		if row.ok {
			pSetTextColor.Call(uintptr(hdc), colorRef(16, 185, 129))
			textOut(hdc, 24, y, "[OK]  ")
		} else {
			pSetTextColor.Call(uintptr(hdc), colorRef(239, 68, 68))
			textOut(hdc, 24, y, "[FAIL]")
		}
		pSetTextColor.Call(uintptr(hdc), colorRef(31, 41, 55))
		textOut(hdc, 100, y, row.name)
		textOut(hdc, 300, y, row.info)
		y += 32
	}
}

func textOut(hdc windows.Handle, x int32, y int32, s string) {
	p, _ := windows.UTF16PtrFromString(s)
	pTextOut.Call(uintptr(hdc), uintptr(x), uintptr(y), uintptr(unsafe.Pointer(p)), uintptr(len([]rune(s))))
}

func colorRef(r, g, b byte) uintptr {
	return uintptr(b)<<16 | uintptr(g)<<8 | uintptr(r)
}

func mustUTF16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

// ---- 托盘 ----
func onTrayReady() {
	systray.SetIcon(iconBytes())
	systray.SetTitle("RF4 Server")
	systray.SetTooltip("RF4 Server - 点击菜单查看状态")
	mStatus := systray.AddMenuItem("查看状态", "打开服务器状态窗口")
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("退出启动器", "仅退出本程序，不影响服务器")
	go func() {
		for {
			select {
			case <-mStatus.ClickedCh:
				mu.Lock()
				h := windowHwnd
				mu.Unlock()
				if h != 0 {
					showWindow(h)
				} else {
					go runWindow()
				}
			case <-mQuit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

func iconBytes() []byte {
	w, h := int16(16), int16(16)
	pixels := make([]byte, 16*16*4)
	for i := 0; i < 16*16; i++ {
		pixels[i*4], pixels[i*4+1], pixels[i*4+2], pixels[i*4+3] = 0xC0, 0x60, 0x20, 0xFF
	}
	mask := make([]byte, 64)
	bmp := []byte{
		40, 0, 0, 0, byte(w), byte(w >> 8), 0, 0, byte(h), byte(h >> 8), 0, 0,
		1, 0, 32, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	}
	bmp[20], bmp[21], bmp[22], bmp[23] = byte(len(pixels)), byte(len(pixels)>>8), byte(len(pixels)>>16), byte(len(pixels)>>24)
	image := append(bmp, pixels...)
	image = append(image, mask...)
	ico := []byte{0, 0, 1, 0, 1, 0, byte(w), byte(h), 0, 0, 0, 0, 1, 0, 32, 0}
	n := len(image)
	ico = append(ico, byte(n), byte(n>>8), byte(n>>16), byte(n>>24), 22, 0, 0, 0)
	return append(ico, image...)
}
