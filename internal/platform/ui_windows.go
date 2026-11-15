//go:build windows

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	advapi32         = syscall.NewLazyDLL("advapi32.dll")
	procMessageBoxW  = user32.NewProc("MessageBoxW")
	procGetTokenInfo = advapi32.NewProc("GetTokenInformation")
)

const (
	mbOK            = 0x00000000
	mbIconError     = 0x00000010
	mbSetForeground = 0x00010000

	tokenIntegrityLevel = 25
	integrityMedium     = 0x2000
	integrityHigh       = 0x3000
)

// sidAndAttributes / tokenMandatoryLabel / sidHeader 对应 Win32 的
// TOKEN_MANDATORY_LABEL 结构，用来读出当前进程的完整性级别。
type sidAndAttributes struct {
	Sid        unsafe.Pointer
	Attributes uint32
}

type tokenMandatoryLabel struct {
	Label sidAndAttributes
}

type sidHeader struct {
	Revision            byte
	SubAuthorityCount   byte
	IdentifierAuthority [6]byte
	SubAuthority        [1]uint32
}

// RestrictedProcess 报告当前进程是否运行在低完整性级别。被安全策略降权的程序
// （例如未签名、来自未知发布者）会以 Low 完整性运行，它启动的浏览器子进程
// 通常打不开窗口或加载不了页面；这时应该改走系统默认浏览器的路径。
func RestrictedProcess() bool {
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return false
	}
	var token syscall.Token
	if err := syscall.OpenProcessToken(h, syscall.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	var size uint32
	procGetTokenInfo.Call(uintptr(token), tokenIntegrityLevel, 0, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return false
	}
	buf := make([]byte, size)
	ok, _, _ := procGetTokenInfo.Call(uintptr(token), tokenIntegrityLevel, uintptr(unsafe.Pointer(&buf[0])), uintptr(size), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return false
	}
	label := (*tokenMandatoryLabel)(unsafe.Pointer(&buf[0]))
	if label.Label.Sid == nil {
		return false
	}
	sid := (*sidHeader)(label.Label.Sid)
	count := int(sid.SubAuthorityCount)
	if count == 0 {
		return false
	}
	subs := (*[1]uint32)(unsafe.Pointer(&sid.SubAuthority[0]))[:count:count]
	return subs[count-1] < integrityMedium
}

// appWindowBrowsers 是按顺序尝试的 Chromium 浏览器；--app 模式会打开一个没有地址栏、
// 没有标签页的独立窗口，看起来就是一个桌面应用，不需要额外安装运行时。
// Chrome 排在 Edge 前面：Edge 在部分机器上会把 --app 落到自己的起始页。
func appWindowBrowsers() []string {
	var candidates []string
	for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		if root == "" {
			continue
		}
		candidates = append(candidates,
			filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"),
		)
	}
	return candidates
}

// OpenAppWindow 用 Chromium 的 --app 模式打开 url，成功时返回浏览器进程和它的退出通道。
// profileDir 非空时给应用窗口单独一个浏览器配置目录：不和用户自己开的浏览器抢窗口，
// 也让我们可以用"进程是否还活着"判断窗口有没有真的打开。
// 没有可用的浏览器、或浏览器启动后立刻退出（例如被安全策略限制）时返回 nil，
// 由调用方退回系统默认浏览器。
// 窗口关闭时浏览器进程退出，调用方据此决定本地服务要不要一起退出。
func OpenAppWindow(url, profileDir string) (*os.Process, <-chan struct{}) {
	for _, browser := range appWindowBrowsers() {
		if info, err := os.Stat(browser); err != nil || info.IsDir() {
			continue
		}
		args := []string{"--app=" + url, "--window-size=1280,860", "--no-first-run", "--no-default-browser-check"}
		if profileDir != "" {
			args = append(args, "--user-data-dir="+profileDir)
		}
		// 不要设 HideWindow：Windows 会把 SW_HIDE 作为初始显示状态传给浏览器，
		// 应用窗口会以隐藏状态创建，看起来就是"打不开"。
		cmd := exec.Command(browser, args...)
		if err := cmd.Start(); err != nil {
			continue
		}
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		select {
		case <-exited:
			// 立刻退出：受限环境里浏览器起不来，或者被已有实例接管，试下一个。
		case <-time.After(3 * time.Second):
			return cmd.Process, exited
		}
	}
	return nil, nil
}

// ShowError 弹出一个系统错误对话框。双击启动的客户端没有终端可看，
// 启动失败必须有个窗口说明原因，否则只是闪一下就没了。
func ShowError(title, message string) {
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	messagePtr, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return
	}
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(messagePtr)), uintptr(unsafe.Pointer(titlePtr)), mbOK|mbIconError|mbSetForeground)
}
