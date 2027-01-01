// Package main — little-timer HTTP 服务器的入口。
//
// 取代 W1 stub。接线:
//
//	┌─────────┐  os.Args   ┌──────────┐  ServeOptions   ┌────────────┐
//	│  main() │ ─────────► │ cli.Cobra│ ──────────────► │ runServer  │
//	└─────────┘            └──────────┘                 └────────────┘
//	                                                           │
//	                                                           ▼
//	                                  SQLite → Settings → Clock → Backup → App
//	                                                           │
//	                                                           ▼
//	                                              Gin router + http.Server
//	                                              （后台 goroutine）
//
// 平台行为:
//
//   - Linux/macOS 默认: 仅 HTTP。webview 窗口需显式开启。
//   - Windows 默认:     Webview。传 --http-only 跳过窗口。
//   - webview 形态下核心不再自己开窗：它拉起窗口子进程
//     （little-timer-ui，`-tags webview` 产物），关窗后核心继续在后台服务。
//
// 信号:
//
//   - SIGINT / SIGTERM: 优雅关闭（HTTP 服务器有 5s 截止时间）
//   - /control/stop（`little-timer stop`）: 同优雅关闭
//   - 窗口进程退出: 核心**不**退出（回到无窗口的后台服务）
//   - 托盘: webview 形态默认常驻（--no-tray 关闭）；托盘宿主不可用时只记
//     日志，核心照常常驻、不阻塞启动
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"little-timer/internal/cli"
	"little-timer/internal/desktop"
	"little-timer/internal/domain"
	httpx "little-timer/internal/http"
	httpapp "little-timer/internal/http/app"
	"little-timer/internal/instance"
	"little-timer/internal/keystore"
	"little-timer/internal/log"
	"little-timer/internal/settings"
	"little-timer/internal/storage"
	"little-timer/internal/tray"
	"little-timer/internal/webview"
)

// shutdownTimeout 是 HTTP 服务器排空在途请求的宽限期，超时后强制关闭。
const shutdownTimeout = 5 * time.Second

// 生命周期里几个对外 HTTP 调用的短超时：单实例探测/唤醒/停止都跑在
// 回环上，超时应短于用户等待耐心。
const (
	probeTimeout       = 500 * time.Millisecond
	showWindowTimeout  = 2 * time.Second
	stopRequestTimeout = 2 * time.Second
)

func main() {
	root := cli.NewRootCmd(cli.Hooks{Serve: runServer, UI: runUI, Stop: runStop})
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// runUI 是 `ui` 子命令的回调：打开窗口并阻塞在主 goroutine 上，
// 直到窗口关闭或被信号终止。窗口进程不做任何 HTTP/SQLite 工作。
func runUI(url string) error {
	return webview.RunURL(url)
}

// runStop 是 `stop` 子命令的回调：读实例文件，请求已在运行的核心实例退出。
func runStop(instancePath string) error {
	info, err := instance.Read(instancePath)
	if err != nil {
		if errors.Is(err, instance.ErrNotFound) {
			return fmt.Errorf("no running instance (实例文件不存在: %s)", instancePath)
		}
		return fmt.Errorf("read instance file: %w", err)
	}
	if err := instance.Stop(info, stopRequestTimeout); err != nil {
		return fmt.Errorf("stop running instance: %w", err)
	}
	fmt.Fprintf(os.Stdout, "stop requested: %s\n", info.URL)
	return nil
}

// windowManager 是核心对窗口子进程的全部需求（*desktop.Supervisor 满足）。
// 抽成接口是为了让 cmd/server 的生命周期测试能注入假窗口进程。
type windowManager interface {
	Start() error
	Stop() error
	Activate() error
	CloseWindow() error
	Wait() int
	State() desktop.State
}

// serverDeps 是 runServer 生命周期里可注入的依赖；默认指向真实实现
// （defaultServerDeps）。测试替换这些字段以驱动编排逻辑，不真起窗口。
type serverDeps struct {
	readInstance   func(path string) (instance.Info, error)
	probe          func(info instance.Info, timeout time.Duration) (bool, error)
	showWindowRPC  func(info instance.Info, timeout time.Duration) error
	writeInstance  func(path string, info instance.Info) error
	removeInstance func(path string) error
	listen         func(addr string) (net.Listener, error)
	newWindow      func(url string) (windowManager, error)
	newTray        func() (tray.Tray, error)
	newToken       func() (string, error)
}

// defaultServerDeps 返回指向真实实现的依赖集合。
func defaultServerDeps() serverDeps {
	return serverDeps{
		readInstance:   instance.Read,
		probe:          instance.Probe,
		showWindowRPC:  instance.ShowWindow,
		writeInstance:  instance.Write,
		removeInstance: instance.Remove,
		listen: func(addr string) (net.Listener, error) {
			return net.Listen("tcp", addr)
		},
		newWindow: newDesktopWindow,
		newTray:   tray.New,
		newToken:  generateToken,
	}
}

// newDesktopWindow 找到窗口二进制并组装监督器，窗口指向 url。
func newDesktopWindow(url string) (windowManager, error) {
	exe, err := desktop.FindUIBinary()
	if err != nil {
		return nil, err
	}
	return desktop.New(exe, url), nil
}

// generateToken 生成 32 字节随机实例 token（hex 编码）。
func generateToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate instance token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// instanceURL 由实际监听地址推导给用户/窗口用的 URL。
//
// 绑定在所有接口（空 / 0.0.0.0 / ::）时用回环地址；控制端点客户端也固定
// 连 127.0.0.1（见 internal/instance），两者保持一致。
func instanceURL(host string, port int) string {
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s/", net.JoinHostPort(host, strconv.Itoa(port)))
}

// listenerPort 取实际监听端口（opts.Port == 0 时由内核分配）。
func listenerPort(ln net.Listener) (int, error) {
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("listener %s is not TCP", ln.Addr())
	}
	return tcp.Port, nil
}

// desktopControl 是 http.Control 的核心侧实现。
//
// webview 形态：ShowWindow 激活已有窗口（没有窗口时才拉起窗口子进程），
// EnterLightweight 关掉窗口，Stop 往 stopCh 发信号。
// http-only 形态：不接窗口（wm == nil），Status().Mode == "http-only" 让
// /control/show-window 返回 409。
type desktopControl struct {
	mode   string
	stopCh chan struct{}
	wm     windowManager

	// mu 串行化窗口启动判断，避免并发 ShowWindow 拉起两个等待 goroutine；
	// 同时保护 onChange（托盘刷新菜单的回调）。
	mu       sync.Mutex
	onChange func(windowRunning bool)
}

var _ httpx.Control = (*desktopControl)(nil)

// ShowWindow 打开界面：窗口已在跑时激活已有窗口（Review Focus #3：第二次
// 点击不能再拉起一个 UI 进程），只在没有窗口时才 Start。
func (c *desktopControl) ShowWindow() error {
	if c.wm == nil {
		return errors.New("window support unavailable")
	}
	if c.wm.State() == desktop.StateWindow {
		// 激活过程中窗口刚好退出（ErrNoWindow）→ 继续走 Start 拉起新窗口。
		if err := c.wm.Activate(); !errors.Is(err, desktop.ErrNoWindow) {
			return err
		}
	}
	return c.startWindow()
}

// EnterLightweight 进入轻量模式：关掉窗口、核心留在后台继续服务。
// 没有窗口时是幂等的 no-op（Supervisor.CloseWindow 返回 nil）。
func (c *desktopControl) EnterLightweight() error {
	if c.wm == nil {
		return errors.New("window support unavailable")
	}
	return c.wm.CloseWindow()
}

// startWindow 拉起窗口并在后台等它退出；窗口退出只记日志，核心继续运行。
func (c *desktopControl) startWindow() error {
	if c.wm == nil {
		return errors.New("window support unavailable")
	}
	c.mu.Lock()
	if c.wm.State() == desktop.StateWindow {
		c.mu.Unlock()
		return nil
	}
	if err := c.wm.Start(); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	c.notifyChange()
	go func() {
		code := c.wm.Wait()
		fmt.Fprintf(os.Stdout, "窗口已关闭，应用在后台运行 (exit=%d)\n", code)
		c.notifyChange()
	}()
	return nil
}

// setOnChange 注册窗口状态变化回调（参数为当前是否有窗口在跑）。回调在
// 窗口拉起成功和窗口退出后触发，供托盘刷新菜单项。
func (c *desktopControl) setOnChange(fn func(windowRunning bool)) {
	c.mu.Lock()
	c.onChange = fn
	c.mu.Unlock()
}

// notifyChange 读取当前窗口状态并通知 onChange。状态读取与回调在 mu 内
// 串行化，避免两次通知交错导致托盘显示过期状态。
func (c *desktopControl) notifyChange() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.onChange == nil {
		return
	}
	c.onChange(c.wm != nil && c.wm.State() == desktop.StateWindow)
}

// Stop 通知主循环退出。必须是非阻塞的：HTTP handler 同步调用它后才写 200。
func (c *desktopControl) Stop() error {
	select {
	case c.stopCh <- struct{}{}:
	default:
	}
	return nil
}

// Status 供 /control/ping 与 show-window 的形态闸门使用。
func (c *desktopControl) Status() httpx.ControlStatus {
	running := c.wm != nil && c.wm.State() == desktop.StateWindow
	return httpx.ControlStatus{Mode: c.mode, WindowRunning: running}
}

// 托盘菜单文案（硬编码中文，与 internal/tray 的菜单示例保持一致；不含
// 任何内部路线词）。
const (
	trayLabelOpen        = "打开界面"
	trayLabelLightweight = "进入轻量模式"
	trayLabelQuit        = "退出"
)

// trayItems 构造托盘的三个菜单项。纯函数：只依赖「窗口是否在跑」和三个
// 回调，便于单测。
//
// Tray 接口只能表达「勾选」（没有单独的禁用态），因此「进入轻量模式」的
// Checked 表示轻量模式当前是否生效：窗口没在跑（核心退到后台）时勾选，
// 窗口在跑时未勾选。已生效时再点该项只是幂等的 CloseWindow。
func trayItems(windowRunning bool, open, lightweight, quit func()) []tray.Item {
	return []tray.Item{
		{Label: trayLabelOpen, Action: open},
		{Label: trayLabelLightweight, Action: lightweight, Checked: !windowRunning},
		{Label: trayLabelQuit, Action: quit},
	}
}

// trayActions 返回托盘三项菜单对应的动作。动作失败只记日志，不退出核心。
func trayActions(ctl *desktopControl) (open, lightweight, quit func()) {
	open = func() {
		if err := ctl.ShowWindow(); err != nil {
			fmt.Fprintf(os.Stderr, "托盘: 打开界面失败: %v\n", err)
		}
	}
	lightweight = func() {
		if err := ctl.EnterLightweight(); err != nil {
			fmt.Fprintf(os.Stderr, "托盘: 进入轻量模式失败: %v\n", err)
		}
	}
	quit = func() {
		// 与 /control/stop 同一条路径：非阻塞通知主循环退出。
		_ = ctl.Stop()
	}
	return open, lightweight, quit
}

// startupProbe 在启动早期（keystore/bootstrap/监听之前）检查是否已有活实例。
//
// 返回 alreadyRunning == true 表示本次不应继续启动：webview 形态已请求
// 活实例唤醒窗口，http-only 形态只需打印 URL。实例文件陈旧（探活失败）时
// 删掉它并返回 false，让本次启动接管。
func startupProbe(opts *cli.ServeOptions, d serverDeps) (alreadyRunning bool, err error) {
	path := instance.Path(opts.DBPath)
	info, readErr := d.readInstance(path)
	if readErr != nil {
		if errors.Is(readErr, instance.ErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("read instance file: %w", readErr)
	}

	alive, _ := d.probe(info, probeTimeout)
	if !alive {
		// 陈旧文件（进程被 SIGKILL / 端口已换主 / token 不符）：删掉继续。
		if rmErr := d.removeInstance(path); rmErr != nil {
			return false, fmt.Errorf("remove stale instance file: %w", rmErr)
		}
		return false, nil
	}

	if !opts.HTTPOnly {
		if showErr := d.showWindowRPC(info, showWindowTimeout); showErr != nil {
			return true, fmt.Errorf("已在运行（%s），但唤醒窗口失败: %w", info.URL, showErr)
		}
		fmt.Fprintf(os.Stdout, "已在运行：%s（已唤醒窗口）\n", info.URL)
		return true, nil
	}
	fmt.Fprintf(os.Stdout, "已在运行：%s（打开该地址即可使用）\n", info.URL)
	return true, nil
}

// runServer 是交给 CLI 的 serve 回调。它先做单实例探测，再组装 App 束、
// 监听 HTTP、写实例文件、拉起窗口子进程，然后等退出触发源。
//
// 返回 error 而非调用 os.Exit，让 Cobra 的 Execute() 能格式化并上报错误
// （与 CLI / settings 包其余部分使用的分层错误约定一致）。
func runServer(opts *cli.ServeOptions) error {
	return runServerWith(opts, defaultServerDeps())
}

// runServerWith 是 runServer 的可注入主体（deps 供生命周期测试替换）。
func runServerWith(opts *cli.ServeOptions, d serverDeps) error {
	// 1. 单实例探测必须在 keystore/bootstrap/监听之前：第二次启动不该
	//    碰 DB、不该抢端口，立即把控制权交还给已在运行的实例。
	alreadyRunning, err := startupProbe(opts, d)
	if err != nil {
		return err
	}
	if alreadyRunning {
		return nil
	}

	// spec §9:打开 DB 之前完成 keystore fail-fast。SecretStorage 惰性构造、
	// Settings 凭据分流、备份重建全都依赖托管 master key 就绪,晚检会让
	// 半接线的 App 带病启动。
	//
	// 后端由 --keystore 选择(auto 跟随平台;file 落 master key 文件,
	// 供无头服务器使用),--key-file 为空时落在 DB 同目录的 keystore.key。
	keyFile := resolveKeyFilePath(opts.DBPath, opts.KeyFile)
	ks, err := selectKeystore(opts.Keystore, keyFile)
	if err != nil {
		// 日志只记错误文本,绝不含任何密钥材料。
		log.Error("server: keystore 选择失败", "error", err.Error())
		return err
	}
	if err := bootstrapKeystore(ks, secretStorePath(opts.DBPath)); err != nil {
		// err 已带 §9 指引文案(linux 后端 unavailable() 内嵌,%w 透传),
		// 由 Cobra Execute 打到 stderr,退出码非 0。日志只记错误文本,
		// 绝不含任何密钥材料。
		log.Error("server: keystore fail-fast", "error", err.Error())
		return err
	}

	app, cleanup, err := bootstrapApp(opts.DBPath, ks)
	if err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	defer cleanup()

	// 2. 先监听拿到真实端口（opts.Port == 0 也能用），再据此拼 URL / 写实例文件。
	addr := net.JoinHostPort(opts.Host, strconv.Itoa(opts.Port))
	ln, err := d.listen(addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	defer func() { _ = ln.Close() }()

	port, err := listenerPort(ln)
	if err != nil {
		return err
	}
	url := instanceURL(opts.Host, port)

	token, err := d.newToken()
	if err != nil {
		return err
	}

	// 3. 组装控制面 + 路由。http-only 形态 wm 保持 nil。
	mode := "webview"
	var wm windowManager
	if opts.HTTPOnly {
		mode = "http-only"
	} else {
		windowURL := url + "?runtime=webview"
		wm, err = d.newWindow(windowURL)
		if err != nil {
			return fmt.Errorf("window: %w", err)
		}
	}
	stopCh := make(chan struct{}, 1)
	ctl := &desktopControl{mode: mode, stopCh: stopCh, wm: wm}

	router := httpx.NewRouterWithControl(app, opts.CORSOrigin, embeddedUIFS(), ctl, token)
	srv := &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		fmt.Fprintf(os.Stdout, "HTTP server listening on %s (db=%s, cors-origin=%s)\n", ln.Addr().String(), opts.DBPath, opts.CORSOrigin)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// 4. 监听成功后写实例文件；退出时删掉（defer 在 srv.Shutdown 之后执行）。
	instancePath := instance.Path(opts.DBPath)
	info := instance.Info{PID: os.Getpid(), Port: port, Token: token, URL: url}
	if err := d.writeInstance(instancePath, info); err != nil {
		_ = srv.Close()
		return fmt.Errorf("write instance file: %w", err)
	}
	defer func() { _ = d.removeInstance(instancePath) }()

	// 5. webview 形态拉起窗口子进程：窗口是子进程，退出不连带核心。
	if !opts.HTTPOnly {
		if err := ctl.startWindow(); err != nil {
			_ = srv.Close()
			return fmt.Errorf("window: %w", err)
		}
		fmt.Fprintln(os.Stdout, "webview mode: 窗口已拉起（关闭窗口后核心继续在后台运行；`little-timer stop` 退出）")
	} else {
		fmt.Fprintln(os.Stdout, "http-only mode: send SIGTERM (Ctrl+C) or run `little-timer stop` to quit")
	}

	// 5b. 托盘：webview 形态默认创建（--no-tray 跳过；http-only 不建）。
	// 托盘宿主不可用（无 StatusNotifierWatcher 等）只记日志，核心照常常驻，
	// 不阻塞启动、不影响退出。defer Close 保证任何退出路径都清掉图标。
	if !opts.HTTPOnly && !opts.NoTray {
		t, trayErr := d.newTray()
		if trayErr != nil {
			fmt.Fprintf(os.Stderr, "托盘不可用，核心继续在后台运行: %v\n", trayErr)
		} else {
			defer t.Close()
			open, lightweight, quit := trayActions(ctl)
			t.OnActivate(open)
			// 先挂状态回调，再按当前状态刷一次菜单：窗口退出若发生在
			// 托盘创建过程中，waiter 的通知不会丢。
			ctl.setOnChange(func(windowRunning bool) {
				t.SetItems(trayItems(windowRunning, open, lightweight, quit))
			})
			ctl.notifyChange()
			fmt.Fprintln(os.Stdout, "托盘已创建（--no-tray 可关闭）")
		}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	// 6. 退出触发源：SIGINT/SIGTERM、HTTP 服务器错误、/control/stop。
	var (
		sig    os.Signal
		srvErr error
	)
	select {
	case sig = <-sigCh:
		fmt.Fprintf(os.Stdout, "\nreceived %s, shutting down...\n", sig)
	case srvErr = <-serverErr:
		fmt.Fprintf(os.Stderr, "HTTP server error: %v\n", srvErr)
	case <-stopCh:
		fmt.Fprintln(os.Stdout, "stop requested via /control/stop, shutting down...")
	}

	// 7. 退出序列：停窗口 → 排空 HTTP（5s）→ 删实例文件（defer）。
	if wm != nil {
		if err := wm.Stop(); err != nil {
			fmt.Fprintf(os.Stderr, "window stop: %v\n", err)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		fmt.Fprintf(os.Stderr, "HTTP shutdown error: %v\n", err)
	}
	return srvErr
}

// ---------------------------------------------------------------------------
// spec §9 —— 启动期 keystore fail-fast(Task 6;v1 与迁移链已整体删除)。
// ---------------------------------------------------------------------------

// legacySecretMagicV1 —— v1 主口令时代 secret 文件的 8 字节 magic(与
// internal/crypto 磁盘格式文档逐字一致;crypto 未导出该常量,cmd/server 侧
// 只做前缀嗅探,不解码内容,故在此镜像而非 import 弱化封装)。v2 magic
// "LTMSEKv2" 是本程序自己的文件,不构成告警理由。
var legacySecretMagicV1 = []byte("LTMSECv1")

// secretStorePath 与 httpapp 内部约定一致:secret blob 与 DB 同目录。
// app 层的同名函数未导出,这里独立推导,避免跨包耦合私有符号。
func secretStorePath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "secret.db")
}

// isV1SecretFile 报告给定路径文件是否以 v1 magic 开头。读不到、太短或前缀
// 不符都返回 false —— 只有确证的 v1 遗留文件才触发提示,垃圾文件不打扰。
func isV1SecretFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, len(legacySecretMagicV1))
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	return bytes.Equal(head, legacySecretMagicV1)
}

// resolveKeyFilePath 决定 --keystore file 的 master key 文件路径:
// --key-file 显式指定时原样使用(相对路径由 OS 按当前目录解析);
// 否则与 DB 同目录的 keystore.key,让同一份数据的密钥跟着数据走。
func resolveKeyFilePath(dbPath, keyFile string) string {
	if keyFile != "" {
		return keyFile
	}
	return filepath.Join(filepath.Dir(dbPath), "keystore.key")
}

// selectKeystore 按 --keystore 选择 master key 托管后端:
//   - "auto"(或空值):平台实现;未注册(nil)时报错,不静默降级。
//   - "file":master key 落在 keyPath 的文件后端,供无头服务器使用。
//   - "secret-service":仅当平台实现确实是 Secret Service 时返回它;
//     其它平台(Windows/Android/占位实现)直接报错,避免语义错位。
//   - 其它取值:报错,不猜测用户意图。
func selectKeystore(kind, keyPath string) (keystore.Keystore, error) {
	switch kind {
	case "auto", "":
		ks := keystore.Current()
		if ks == nil {
			return nil, fmt.Errorf("%w: 平台 keystore 未注册(当前构建目标没有可用的密钥托管实现);"+
				"无头服务器可用 `--keystore file --key-file <路径>` 启动", keystore.ErrUnavailable)
		}
		return ks, nil
	case "file":
		return keystore.NewFileKeystore(keyPath), nil
	case "secret-service":
		ks := keystore.Current()
		if ks != nil && ks.Name() == "secret-service" {
			return ks, nil
		}
		return nil, fmt.Errorf("%w: 当前平台没有可用的 secret-service 后端;"+
			"无头服务器可用 `--keystore file --key-file <路径>` 启动", keystore.ErrUnavailable)
	default:
		return nil, fmt.Errorf("未知的 keystore 后端 %q(可选: auto、secret-service、file)", kind)
	}
}

// bootstrapKeystore 是 spec §9 启动序列的决策函数(不退出),便于表驱动单测:
//   - Available() 失败 → fail-fast(Review Focus #4:没有迁移等待分支——v1
//     解密路径已随迁移链整体删除,磁盘上的 v1 文件不再可救回)。指引文案由
//     后端错误自带,%w 透传,绝不重写(Review Focus #5:sway/headless 机器
//     要看到可操作命令)。
//   - Available() 通过 → EnsureMasterKey();失败同样 fail-fast。
//   - 就绪成功后磁盘上仍是 v1("LTMSECv1")文件 → 只记一行 warn 提示用户去
//     设置里重置凭据;不退出、不删文件(清理由用户显式操作)。
//   - ks == nil(平台实现未注册)按 ErrUnavailable fail-fast。
//
// 错误文本只含原因,不含密钥材料;warn 行同样不含任何凭据内容。
func bootstrapKeystore(ks keystore.Keystore, secretDBPath string) error {
	if ks == nil {
		return fmt.Errorf("%w: 平台 keystore 未注册(当前构建目标没有可用的密钥托管实现)%s",
			keystore.ErrUnavailable, headlessKeystoreHint(ks))
	}
	if err := ks.Available(); err != nil {
		return withHeadlessKeystoreHint(ks, fmt.Errorf("keystore 不可用: %w", err))
	}
	if err := ks.EnsureMasterKey(); err != nil {
		return withHeadlessKeystoreHint(ks, fmt.Errorf("keystore 就绪但建立 master key 失败: %w", err))
	}
	if isV1SecretFile(secretDBPath) {
		log.Warn("server: 检测到不再支持的 v1 凭据文件,请在设置中重置凭据")
	}
	return nil
}

// headlessHint 是无头/服务器环境没有平台密钥托管时的替代启动方式提示。
// 只给命令形状,不含任何密钥材料。
const headlessHint = "；无头服务器可用 `--keystore file --key-file <路径>` 启动"

// headlessKeystoreHint 返回提示后缀;已经选了 file 后端时不再提示(本就
// 走的是文件托管,建议用同样的 flag 没有意义)。
func headlessKeystoreHint(ks keystore.Keystore) string {
	if ks != nil && ks.Name() == "file" {
		return ""
	}
	return headlessHint
}

// withHeadlessKeystoreHint 给启动期 keystore 错误补上无头部署提示,
// 错误链(%w)保持可 errors.Is / errors.As。
func withHeadlessKeystoreHint(ks keystore.Keystore, err error) error {
	hint := headlessKeystoreHint(ks)
	if hint == "" {
		return err
	}
	return fmt.Errorf("%w%s", err, hint)
}

// bootstrapApp 接线 SQLite → Settings → Clock → Backup → App 链。
// ks 是启动期选定的 keystore,在 App 构造后、Secrets() 之前注入,
// 保证凭据存储与启动期 fail-fast 校验用的是同一个后端。
// 返回 App 和一个 cleanup 函数，后者关闭 DB 并反初始化时钟管理器。
func bootstrapApp(dbPath string, ks keystore.Keystore) (*httpapp.App, func(), error) {
	sqlite := storage.NewSqliteManager().Init(dbPath)
	if err := sqlite.Open(); err != nil {
		return nil, nil, fmt.Errorf("open sqlite: %w", err)
	}
	if err := sqlite.Migrate(); err != nil {
		_ = sqlite.Close()
		return nil, nil, fmt.Errorf("migrate: %w", err)
	}

	sm, err := settings.NewFromSqliteManager(sqlite, dbPath)
	if err != nil {
		_ = sqlite.Close()
		return nil, nil, fmt.Errorf("settings: %w", err)
	}

	clk := domain.NewClockManager(sm.BuildClockConfig())

	// 备份可选——从持久化的 BackupConfig 重建;RebuildBackup 会回退到
	// local 适配器，只有回退也失败时才返回错误（本进程禁用备份）。
	a := httpapp.NewApp(clk, sm, sqlite, nil, dbPath)
	a.Keystore = ks
	// 尽早建凭据存储并接线 SettingsManager:Rebuild 及后续配置保存
	// 路径都需要已接线的 secret store(Task 4 的凭据分流)。
	_ = a.Secrets()
	if err := a.Rebuild(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "warning: backup disabled (%v)\n", err)
	}

	cleanup := func() {
		clk.Deinit()
		if err := sqlite.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "sqlite close: %v\n", err)
		}
	}
	return a, cleanup, nil
}
