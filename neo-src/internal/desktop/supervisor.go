// Package desktop 管理「核心进程 + 窗口进程」形态下的窗口子进程。
//
// 形态分工：
//
//	核心（little-timer，不带 webview tag）── spawn ──► 窗口（little-timer-ui，带 webview tag）
//	  HTTP server / SQLite / 计时 / MCP                webview.New → Navigate → Run
//	  常驻后台，窗口关了也继续服务                        窗口一关 → 进程退出
//
// 本包只做一件事：按名字拉起一个可执行文件并盯着它的生命周期。它**不**
// import internal/webview —— 核心二进制因此不会链上 GTK/WebKit；窗口
// 二进制是另一个进程，用 `ui --url <url>` 打开窗口。
//
// 平台差异（子进程属性、结束信号、窗口二进制名）拆在 spawn_unix.go /
// spawn_windows.go；窗口二进制查找在 locate.go。
//
// 本包不做托盘、不做后台到点提醒、不碰 Linux 默认桌面入口。
package desktop

import (
	"errors"
	"os/exec"
	"sync"
)

// State 是监督器状态：窗口进程在不在跑。
type State int

const (
	// StateIdle —— 没有窗口进程（窗口被关了、或还没拉起）。
	StateIdle State = iota
	// StateWindow —— 窗口进程在跑。
	StateWindow
)

// String 让日志与测试输出可读。
func (s State) String() string {
	switch s {
	case StateIdle:
		return "idle"
	case StateWindow:
		return "window"
	default:
		return "unknown"
	}
}

// ErrNoWindow 表示当前没有窗口进程在跑（Activate 无法激活已有窗口，调用方
// 应转去 Start）。
var ErrNoWindow = errors.New("desktop: no window process running")

// windowTitle 是窗口标题字面量，必须与 internal/webview 的 Title 相同
// （两边各写一次常量并在测试里钉住相等，避免 desktop 包链接 webview /
// GTK）。Windows 上按标题 FindWindowW 激活/关窗依赖它。
const windowTitle = "Little Timer"

// WindowTitle 返回窗口标题（= internal/webview.Title 的同一字面量）。
func WindowTitle() string { return windowTitle }

// process 是窗口子进程的最小句柄。
//
// 把 *exec.Cmd 包一层而不是直接用 *exec.Cmd，是为了测试能注入假启动器
// （假进程由测试自己控制退出时机）。
type process interface {
	// Wait 阻塞到进程退出并返回退出码。
	Wait() int
	// Signal 请求进程结束（unix: SIGTERM；windows: Kill）。
	Signal() error
	// Activate 把已有窗口带到前台（unix: SIGUSR2；windows: FindWindowW +
	// ShowWindow + SetForegroundWindow）。
	Activate() error
	// CloseWindow 请求窗口优雅关闭（unix: SIGTERM；windows: WM_CLOSE，
	// 找不到窗口时回落 Kill）。
	CloseWindow() error
}

// spawnFunc 拉起一个子进程并返回它的句柄。
type spawnFunc func(exe string, args []string) (process, error)

// windowProc 是一次拉起的窗口进程 + 它的退出信号。
type windowProc struct {
	proc process
	done chan struct{} // 进程退出后关闭
	code int           // 退出码（写完才 close(done)）
}

// Supervisor 管理窗口子进程的生命周期。
//
// 线程安全：State / Start / Stop / Wait 都可能被不同 goroutine 调用
// （Task 6 里核心在后台 goroutine 上等窗口退出，同时 HTTP 控制端点
// 可能唤回窗口）。
type Supervisor struct {
	exePath string // 窗口二进制路径
	url     string // 窗口要打开的地址
	spawn   spawnFunc

	mu       sync.Mutex
	cur      *windowProc // 当前这次拉起（nil = 没有窗口进程）
	lastExit int         // 最近一次窗口进程的退出码
}

// New 构造监督器；exePath 是窗口二进制路径，url 是窗口要打开的地址。
//
// 窗口进程按 `little-timer-ui ui --url <url>` 拉起 —— 与核心二进制的
// `ui` 子命令约定一致（同一个源码树、两个构建产物）。
func New(exePath, url string) *Supervisor {
	return &Supervisor{exePath: exePath, url: url, spawn: execSpawn}
}

// State 返回当前状态。
func (s *Supervisor) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != nil {
		return StateWindow
	}
	return StateIdle
}

// Start 拉起窗口进程；已在跑时是 no-op（返回 nil）。
//
// 拉起失败（窗口二进制不存在、不可执行）时返回错误，状态保持 StateIdle。
func (s *Supervisor) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != nil {
		return nil
	}

	p, err := s.spawn(s.exePath, []string{"ui", "--url", s.url})
	if err != nil {
		return err
	}

	w := &windowProc{proc: p, done: make(chan struct{})}
	s.cur = w

	// 后台等窗口退出：退出即把状态落回 StateIdle，核心继续在后台跑
	// （窗口进程崩了也不连带核心退出）。
	go func() {
		code := p.Wait()
		s.mu.Lock()
		w.code = code
		s.lastExit = code
		if s.cur == w {
			s.cur = nil
		}
		close(w.done)
		s.mu.Unlock()
	}()

	return nil
}

// Stop 结束窗口进程（Linux: SIGTERM；Windows: Kill）。
//
// 没有窗口进程时返回 nil —— 幂等，便于退出序列里直接调用。
// Stop 只发信号、不等待：等待交给 Wait。
func (s *Supervisor) Stop() error {
	s.mu.Lock()
	w := s.cur
	s.mu.Unlock()
	if w == nil {
		return nil
	}
	return w.proc.Signal()
}

// Activate 激活已有窗口：窗口在跑时把激活请求交给窗口进程（unix：给子进程
// 发 SIGUSR2，窗口收到后 gtk_window_present；windows：FindWindowW +
// ShowWindow(SW_RESTORE) + SetForegroundWindow）。
//
// 没有窗口进程在跑时返回 ErrNoWindow —— 调用方据此转去 Start()。
func (s *Supervisor) Activate() error {
	s.mu.Lock()
	w := s.cur
	s.mu.Unlock()
	if w == nil {
		return ErrNoWindow
	}
	return w.proc.Activate()
}

// CloseWindow 请求窗口优雅关闭：unix 给子进程发 SIGTERM（窗口进程安全
// 终止主循环）；windows 向窗口发 WM_CLOSE，找不到窗口时回落 Kill。
//
// 没有窗口进程时返回 nil（幂等，便于「进入轻量模式」等调用点直接调用）。
// 只发请求、不等待退出；等待交给 Wait。
func (s *Supervisor) CloseWindow() error {
	s.mu.Lock()
	w := s.cur
	s.mu.Unlock()
	if w == nil {
		return nil
	}
	return w.proc.CloseWindow()
}

// Wait 阻塞到窗口进程退出，并把状态置回 StateIdle。返回进程退出码。
//
// 没有窗口进程时立即返回：上一次窗口进程的退出码（从未拉起过则是 0）。
func (s *Supervisor) Wait() int {
	s.mu.Lock()
	w := s.cur
	last := s.lastExit
	s.mu.Unlock()
	if w == nil {
		return last
	}

	<-w.done

	s.mu.Lock()
	code := w.code
	s.mu.Unlock()
	return code
}

// execSpawn 用 exec.Command 拉起窗口子进程。
func execSpawn(exe string, args []string) (process, error) {
	cmd := exec.Command(exe, args...)
	configureWindowProcess(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execProcess{cmd: cmd}, nil
}

// execProcess 把 *exec.Cmd 适配成 process 接口。
type execProcess struct {
	cmd *exec.Cmd
}

// Wait 阻塞到进程退出并返回退出码。启动失败之类的非退出错误按 -1 记
// （这种情况下进程本来就没跑起来）。
func (p *execProcess) Wait() int {
	err := p.cmd.Wait()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// Signal 请求窗口进程结束（平台差异见 spawn_*.go）。
func (p *execProcess) Signal() error {
	if p.cmd.Process == nil {
		return nil
	}
	return terminateProcess(p.cmd.Process)
}

// Activate 激活已有窗口（平台差异见 activate_unix.go / activate_windows.go）。
func (p *execProcess) Activate() error {
	if p.cmd.Process == nil {
		return nil
	}
	return activateProcess(p.cmd.Process)
}

// CloseWindow 请求窗口优雅关闭（平台差异见 activate_unix.go / activate_windows.go）。
func (p *execProcess) CloseWindow() error {
	if p.cmd.Process == nil {
		return nil
	}
	return closeWindowProcess(p.cmd.Process)
}
