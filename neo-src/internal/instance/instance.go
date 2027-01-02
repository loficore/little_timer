// Package instance 管理核心进程的实例文件（instance.json）以及
// `/control/*` 控制端点的客户端调用。
//
// 实例文件与 SQLite 数据库同目录，权限 0600：里面有控制端点的
// Bearer token，同机其它用户不应读到。文件由核心进程启动时写入、
// 退出时删除；后续启动用 Probe 判断它是「活实例」还是陈旧残留。
package instance

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrNotFound 表示实例文件不存在或内容损坏（两者对调用方等价：
// 没有可用的实例信息）。
var ErrNotFound = errors.New("instance: not found")

// Info 是 instance.json 的内容。
type Info struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"`
	URL   string `json:"url"`
}

// Path 返回给定数据库路径对应的实例文件路径（同目录的 instance.json）。
func Path(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "instance.json")
}

// Write 原子写入实例文件，权限 0600（同目录临时文件 + rename）。
// 读者要么看到旧的完整内容，要么看到新的完整内容，不会读到半个 JSON。
func Write(path string, info Info) error {
	data, err := json.Marshal(info)
	if err != nil {
		return fmt.Errorf("instance: marshal: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".instance-*.tmp")
	if err != nil {
		return fmt.Errorf("instance: create temp: %w", err)
	}
	tmp := f.Name()
	cleanup := func() { _ = os.Remove(tmp) }

	// CreateTemp 在 unix 上已是 0600；显式 Chmod 保证各平台一致。
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("instance: chmod temp: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("instance: write temp: %w", err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return fmt.Errorf("instance: close temp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		cleanup()
		return fmt.Errorf("instance: rename: %w", err)
	}
	return nil
}

// Read 读取实例文件。文件不存在或内容损坏都返回 ErrNotFound。
func Read(path string) (Info, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Info{}, ErrNotFound
		}
		return Info{}, fmt.Errorf("instance: read: %w", err)
	}
	var info Info
	if err := json.Unmarshal(data, &info); err != nil {
		return Info{}, fmt.Errorf("%w: corrupt instance file: %v", ErrNotFound, err)
	}
	return info, nil
}

// Remove 删除实例文件；文件本就不存在时视为成功（幂等清理）。
func Remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("instance: remove: %w", err)
	}
	return nil
}

// Probe 询问已运行实例是否还活着（GET /control/ping）。
//
// 200 → (true, nil)；404（token 不符或端点不存在）→ (false, nil)；
// 连接错误或其它状态码 → (false, err)。
func Probe(info Info, timeout time.Duration) (bool, error) {
	status, _, err := doControlRequest(http.MethodGet, info, "/control/ping", timeout)
	if err != nil {
		return false, err
	}
	switch status {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("instance: ping: unexpected status %d", status)
	}
}

// ShowWindow 请求实例打开窗口（POST /control/show-window）。
func ShowWindow(info Info, timeout time.Duration) error {
	return expectOK(http.MethodPost, info, "/control/show-window", timeout)
}

// Stop 请求实例退出（POST /control/stop）。
func Stop(info Info, timeout time.Duration) error {
	return expectOK(http.MethodPost, info, "/control/stop", timeout)
}

func expectOK(method string, info Info, path string, timeout time.Duration) error {
	status, body, err := doControlRequest(method, info, path, timeout)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		if body != "" {
			return fmt.Errorf("instance: %s %s: status %d: %s", method, path, status, body)
		}
		return fmt.Errorf("instance: %s %s: status %d", method, path, status)
	}
	return nil
}

func doControlRequest(method string, info Info, path string, timeout time.Duration) (int, string, error) {
	url := fmt.Sprintf("http://127.0.0.1:%d%s", info.Port, path)
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return 0, "", fmt.Errorf("instance: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return resp.StatusCode, strings.TrimSpace(string(body)), nil
}
