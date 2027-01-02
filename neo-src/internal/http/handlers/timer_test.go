// Package handlers —— Timer handler 测试。
package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"little-timer/internal/domain"
	"little-timer/internal/http/app"
	"little-timer/internal/keystore/keystoretest"
	"little-timer/internal/settings"
	"little-timer/internal/storage"
	"little-timer/internal/timer"
)

// newTestApp 为集成式 handler 测试构建带真实 SQLite + SettingsManager 的
// 真 App。
func newTestApp(t *testing.T) *app.App {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

	sqlite := storage.NewSqliteManager().Init(dbPath)
	if err := sqlite.Open(); err != nil {
		t.Fatalf("sqlite open: %v", err)
	}
	if err := sqlite.Migrate(); err != nil {
		t.Fatalf("sqlite migrate: %v", err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })

	sm, err := settings.NewFromSqliteManager(sqlite, dbPath)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}

	a := app.NewApp(
		domain.NewClockManager(domain.NewDefaultClockTaskConfig()),
		sm,
		sqlite,
		nil, // backup
		dbPath,
	)
	// 去锁化(Task 5):注入内存 keystore 并接线凭据 store,使 LLM Key 等
	// Store/Retrieve/Delete 在无 keyring daemon 的 CI 上也能真实落盘。
	a.Keystore = keystoretest.New("secret-service", true)
	_ = a.Secrets()
	return a
}

// setupTestRouter 构建只注册 timer 路由的 gin.Engine。
func setupTestRouter(t *testing.T, a *app.App) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()

	r.Use(func(c *gin.Context) {
		c.Set("app", a)
		c.Next()
	})

	r.GET("/api/state", TimerState)
	r.GET("/api/timer/progress", TimerProgress)
	r.POST("/api/start", TimerStart)
	r.POST("/api/pause", TimerPause)
	r.POST("/api/reset", TimerReset)
	r.POST("/api/finish", TimerFinish)
	r.POST("/api/timer/finish", TimerFinish)
	r.POST("/api/mode", TimerMode)
	r.POST("/api/timer/rest", TimerStartRest)
	r.GET("/api/timer/config", TimerConfig)
	r.POST("/api/timer/config", TimerUpdateConfig)

	return r
}

func TestTimer_GetState_NoActiveSession(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/state: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if isRunning, ok := got["is_running"].(bool); !ok || isRunning {
		t.Errorf("is_running = %v, want false (no active session)", isRunning)
	}

	if _, ok := got["timezone"]; !ok {
		t.Errorf("missing timezone field in response")
	}

	if _, ok := got["habit_id"]; ok {
		t.Errorf("habit_id should not be present without active session")
	}
}

func TestTimer_GetState_TimezonePresent(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	r.ServeHTTP(w, req)

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	tz, ok := got["timezone"]
	if !ok {
		t.Fatal("timezone field missing")
	}
	if _, ok := tz.(float64); !ok {
		t.Errorf("timezone = %T, want number", tz)
	}
}

// TestTimerState_HydrationFields 保证 GET /api/state 带上窗口重建后水合
// 计时进度所需的字段。未启动时：started=false、is_paused=true，配置回退到
// 内存时钟默认值；运行中：started=true、is_paused=false。
func TestTimerState_HydrationFields(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	getState := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/state: code = %d, body = %s", w.Code, w.Body.String())
		}
		var got map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("response not JSON: %v", err)
		}
		return got
	}

	got := getState()

	for _, key := range []string{"is_paused", "started", "work_duration", "rest_duration", "loop_count"} {
		if _, ok := got[key]; !ok {
			t.Errorf("missing key %q in state response", key)
		}
	}
	// R1：/api/state 不再发布 remaining，前端按 elapsed + 配置自行推导。
	if _, ok := got["remaining"]; ok {
		t.Errorf("state response must not include %q", "remaining")
	}

	if started, ok := got["started"].(bool); !ok || started {
		t.Errorf("started = %v, want false (未启动)", got["started"])
	}
	if paused, ok := got["is_paused"].(bool); !ok || !paused {
		t.Errorf("is_paused = %v, want true (未启动)", got["is_paused"])
	}
	if wd, ok := got["work_duration"].(float64); !ok || wd != 1500 {
		t.Errorf("work_duration = %v, want 1500 (无活动 session 时回退到内存时钟默认值)", got["work_duration"])
	}

	// 运行中态：started=true、is_paused=false。
	a.Lock()
	startTimerSessionLocked(t, a, nil, 1500)
	a.Unlock()

	got = getState()
	if started, ok := got["started"].(bool); !ok || !started {
		t.Errorf("started = %v, want true (运行中)", got["started"])
	}
	if paused, ok := got["is_paused"].(bool); !ok || paused {
		t.Errorf("is_paused = %v, want false (运行中)", got["is_paused"])
	}
	if wd, ok := got["work_duration"].(float64); !ok || wd != 1500 {
		t.Errorf("work_duration = %v, want 1500", got["work_duration"])
	}
}

// TestTimerState_ConfigFromActiveSessionRow 验证 R2：水合的配置字段来自
// 活动 timer_sessions 行，而不是内存时钟 —— Operations.Start 只把用户
// 选择的时长/循环写进 DB 行，不更新内存时钟配置。
func TestTimerState_ConfigFromActiveSessionRow(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	// 内存时钟是默认的 25 分钟倒计时；这里启动 300s/60s/2 轮的正计时，
	// 故意让行里的值与内存时钟配置不同。
	body := bytes.NewBufferString(`{"mode":"stopwatch","work_duration":300,"rest_duration":60,"loop_count":2}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/start", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/start: code = %d, body = %s", w.Code, w.Body.String())
	}

	// 前提：内存时钟仍是默认倒计时 25 分钟，证明下面的返回值来自 DB 行。
	if st := a.Clock.Update(); st.GetMode() != domain.CountdownMode || st.GetWorkDurationSeconds() != 1500 {
		t.Fatalf("in-memory clock = mode %v work %d, want default countdown/1500",
			st.GetMode(), st.GetWorkDurationSeconds())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/state", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/state: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["mode"] != "stopwatch" {
		t.Errorf("mode = %v, want stopwatch (from active session row)", got["mode"])
	}
	if wd, ok := got["work_duration"].(float64); !ok || wd != 300 {
		t.Errorf("work_duration = %v, want 300 (from active session row)", got["work_duration"])
	}
	if rd, ok := got["rest_duration"].(float64); !ok || rd != 60 {
		t.Errorf("rest_duration = %v, want 60 (from active session row)", got["rest_duration"])
	}
	if lc, ok := got["loop_count"].(float64); !ok || lc != 2 {
		t.Errorf("loop_count = %v, want 2 (from active session row)", got["loop_count"])
	}
	if started, ok := got["started"].(bool); !ok || !started {
		t.Errorf("started = %v, want true", got["started"])
	}
	if paused, ok := got["is_paused"].(bool); !ok || paused {
		t.Errorf("is_paused = %v, want false", got["is_paused"])
	}
}

func TestTimer_GetProgress_NoActiveSession(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/timer/progress", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/timer/progress: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["session_id"] != nil {
		t.Errorf("session_id = %v, want nil (no active session)", got["session_id"])
	}

	if got["habit_id"] != nil {
		t.Errorf("habit_id = %v, want nil (no active session)", got["habit_id"])
	}

	for _, key := range []string{"mode", "is_running", "is_paused", "is_finished", "elapsed_seconds", "remaining_seconds", "in_rest"} {
		if _, ok := got[key]; !ok {
			t.Errorf("missing key %q in progress response", key)
		}
	}
}

func TestTimer_GetProgress_WithActiveSession(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	a.Lock()
	sessionID := startTimerSessionLocked(t, a, nil, 25*60)
	a.Unlock()

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/timer/progress", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/timer/progress: code = %d", w.Code)
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	gotSessionID := int64(got["session_id"].(float64))
	if gotSessionID != sessionID {
		t.Errorf("session_id = %d, want %d", gotSessionID, sessionID)
	}
}

func TestTimer_Start_FreshStart(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	// 省略 habit_id 是因为测试 DB 里没有 habits —— foreign_keys=ON 会拒绝
	// 悬空外键。
	body := bytes.NewBufferString(`{"mode": "countdown", "work_duration": 1500, "rest_duration": 300, "loop_count": 4}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/start", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/start: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "started" {
		t.Errorf("status = %v, want started", got["status"])
	}
	if got["session_id"] == nil {
		t.Error("missing session_id in response")
	}
}

func TestTimer_Start_AlreadyRunning_Paused(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	a.Lock()
	sessionID := startTimerSessionLocked(t, a, nil, 25*60)
	a.Timer.Pause()
	a.Unlock()

	body := bytes.NewBufferString(`{"habit_id": 456}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/start", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/start (paused): code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "started" {
		t.Errorf("status = %v, want started (resumed)", got["status"])
	}
	gotSessionID := int64(got["session_id"].(float64))
	if gotSessionID != sessionID {
		t.Errorf("session_id = %d, want original %d", gotSessionID, sessionID)
	}
}

func TestTimer_Start_AlreadyRunning_Finished(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	a.Lock()
	startTimerSessionLocked(t, a, nil, 25*60)
	a.Clock.HandleEvent(domain.UserFinishTimerEvent{})
	a.Timer.SaveProgress()
	a.Unlock()

	body := bytes.NewBufferString(`{}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/start", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/start (finished): code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "started" {
		t.Errorf("status = %v, want started (new session)", got["status"])
	}
}

func TestTimer_Start_InvalidJSON(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(`{invalid json}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/start", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/start (invalid json): code = %d", w.Code)
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "started" {
		t.Errorf("status = %v, want started (defaults)", got["status"])
	}
}

func TestTimer_Start_MissingFields_UsesDefaults(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(`{}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/start", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/start (empty): code = %d", w.Code)
	}

	a.RLock()
	sessionID := a.CurrentTimerSessionID
	a.RUnlock()

	if sessionID == nil {
		t.Fatal("session not created")
	}

	row, err := a.SQLite.Timers().GetTimerSessionByID(*sessionID)
	if err != nil {
		t.Fatalf("GetTimerSessionByID: %v", err)
	}

	if row.Mode != "stopwatch" {
		t.Errorf("mode = %s, want stopwatch (default)", row.Mode)
	}
	// CreateTimerSession 在插入时写 elapsed_seconds=0；请求的工作时长被
	// 记录到 work_duration。
	if row.WorkDuration != 25*60 {
		t.Errorf("work_duration = %d, want %d (default)", row.WorkDuration, 25*60)
	}
}

func TestTimer_Pause_Normal(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	a.Lock()
	startTimerSessionLocked(t, a, nil, 25*60)
	a.Unlock()

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/pause", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/pause: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "paused" {
		t.Errorf("status = %v, want paused", got["status"])
	}

	state := a.Clock.Update()
	if !state.IsPaused() {
		t.Error("clock state is not paused after pause")
	}
}

func TestTimer_Reset_Normal(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	a.Lock()
	startTimerSessionLocked(t, a, nil, 25*60)
	a.Unlock()

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/reset", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/reset: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "reset" {
		t.Errorf("status = %v, want reset", got["status"])
	}

	a.RLock()
	sessionID := a.CurrentTimerSessionID
	habitID := a.CurrentHabitID
	a.RUnlock()

	if sessionID != nil {
		t.Errorf("session_id = %v, want nil after reset", sessionID)
	}
	if habitID != nil {
		t.Errorf("habit_id = %v, want nil after reset", habitID)
	}
}

func TestTimer_Finish_Success(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	habitID := createTestHabit(t, a)
	a.Lock()
	startTimerSessionLocked(t, a, &habitID, 25*60)
	a.Unlock()

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/finish", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/finish: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "finished" {
		t.Errorf("status = %v, want finished", got["status"])
	}
	if got["elapsed_seconds"] == nil {
		t.Error("missing elapsed_seconds in response")
	}
}

func TestTimer_Finish_FallbackPath(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	habitID := createTestHabit(t, a)
	a.Lock()
	startTimerSessionLocked(t, a, &habitID, 25*60)
	a.Unlock()

	// 模拟时间流逝
	time.Sleep(100 * time.Millisecond)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/finish", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/finish: code = %d", w.Code)
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "finished" {
		t.Errorf("status = %v, want finished", got["status"])
	}
}

func TestTimer_Finish_NoHabit_NoSession(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/finish", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/finish (no session): code = %d", w.Code)
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "finished" {
		t.Errorf("status = %v, want finished", got["status"])
	}
}

func TestTimer_ModeSwitch_Countdown(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(`{"mode": "countdown"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/mode", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/mode countdown: code = %d", w.Code)
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "mode_changed" {
		t.Errorf("status = %v, want mode_changed", got["status"])
	}
	if got["new_mode"] != "countdown" {
		t.Errorf("new_mode = %v, want countdown", got["new_mode"])
	}
}

func TestTimer_ModeSwitch_Stopwatch(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(`{"mode": "stopwatch"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/mode", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/mode stopwatch: code = %d", w.Code)
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "mode_changed" {
		t.Errorf("status = %v, want mode_changed", got["status"])
	}
	if got["new_mode"] != "stopwatch" {
		t.Errorf("new_mode = %v, want stopwatch", got["new_mode"])
	}
}

func TestTimer_ModeSwitch_InvalidMode(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(`{"mode": "invalid"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/mode", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/mode (invalid): code = %d", w.Code)
	}

	got := strings.TrimSpace(w.Body.String())
	if got != "{}" {
		t.Errorf("body = %q, want {}", got)
	}
}

func TestTimer_ModeSwitch_EmptyBody(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(``)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/mode", body)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/mode (empty): code = %d", w.Code)
	}

	got := strings.TrimSpace(w.Body.String())
	if got != "{}" {
		t.Errorf("body = %q, want {}", got)
	}
}

func TestTimer_ModeSwitch_JSONParseFailure(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(`{invalid json}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/mode", body)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/mode (parse fail): code = %d", w.Code)
	}

	got := strings.TrimSpace(w.Body.String())
	if got != "{}" {
		t.Errorf("body = %q, want {}", got)
	}
}

func TestTimer_StartRest_Normal(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/timer/rest", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/timer/rest: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "rest_started" {
		t.Errorf("status = %v, want rest_started", got["status"])
	}
	if got["rest_seconds"] != float64(5*60) {
		t.Errorf("rest_seconds = %v, want %d", got["rest_seconds"], 5*60)
	}

	state := a.Clock.Update()
	if state.GetMode() != domain.CountdownMode {
		t.Errorf("mode = %v, want countdown", state.GetMode())
	}
}

func TestTimer_Config_Get(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/timer/config", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/timer/config: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	for _, key := range []string{"default_mode", "countdown", "stopwatch"} {
		if _, ok := got[key]; !ok {
			t.Errorf("missing key %q in config response", key)
		}
	}

	countdown, ok := got["countdown"].(map[string]any)
	if !ok {
		t.Fatal("countdown field is not an object")
	}
	for _, key := range []string{"duration_seconds", "loop", "loop_count", "loop_interval_seconds"} {
		if _, ok := countdown[key]; !ok {
			t.Errorf("missing countdown key %q", key)
		}
	}

	stopwatch, ok := got["stopwatch"].(map[string]any)
	if !ok {
		t.Fatal("stopwatch field is not an object")
	}
	if _, ok := stopwatch["max_seconds"]; !ok {
		t.Error("missing stopwatch.max_seconds")
	}
}

func TestTimer_UpdateConfig_ValidPartial(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	// 省略 default_mode 是因为 ClockTaskConfig.DefaultMode 是 ModeEnum
	// （int）而非字符串 —— 把 "countdown" 当字符串传会让严格 JSON bind 失败。
	body := bytes.NewBufferString(`{"countdown": {"duration_seconds": 1800}}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/timer/config", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/timer/config: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["status"] != "config_updated" {
		t.Errorf("status = %v, want config_updated", got["status"])
	}
}

func TestTimer_UpdateConfig_InvalidJSON(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(`{invalid json}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/timer/config", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/timer/config (invalid): code = %d, want 400", w.Code)
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if got["error"] != "invalid json" {
		t.Errorf("error = %v, want 'invalid json'", got["error"])
	}
}

// TestTimerStart_AssociatesTask 先建 task，再用 StartInput{TaskID} 启动计时；
// 持久化的 timer_session 行 task_id 等于该任务 id，且任务状态不被自动修改。
func TestTimerStart_AssociatesTask(t *testing.T) {
	a := newTestApp(t)
	taskID, err := a.SQLite.Tasks().CreateTask("Focus task", "manual")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	a.Lock()
	res, err := a.Timer.Start(timer.StartInput{TaskID: &taskID})
	a.Unlock()
	if err != nil {
		t.Fatalf("timer.Start: %v", err)
	}

	row, err := a.SQLite.Timers().GetTimerSessionByID(res.SessionID)
	if err != nil {
		t.Fatalf("GetTimerSessionByID: %v", err)
	}
	if row.TaskID == nil || *row.TaskID != taskID {
		t.Errorf("task_id = %v, want %d", row.TaskID, taskID)
	}

	task, _, err := a.SQLite.Tasks().GetTask(taskID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if task.Status != domain.TaskStatusInbox {
		t.Errorf("task status = %q, want unchanged inbox", task.Status)
	}
}

// TestTimerStart_InvalidTaskID 不存在的 task_id 走 HTTP 返回 400，且不落库。
func TestTimerStart_InvalidTaskID(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)

	body := bytes.NewBufferString(`{"task_id": 999999}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/start", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/start invalid task: code = %d, want 400, body = %s", w.Code, w.Body.String())
	}
	a.RLock()
	sessionID := a.CurrentTimerSessionID
	a.RUnlock()
	if sessionID != nil {
		t.Errorf("session created despite invalid task id: %d", *sessionID)
	}
}

// TestTimerHTTPStart_PassesTaskID 验证 HTTP POST /api/start 透传 task_id。
func TestTimerHTTPStart_PassesTaskID(t *testing.T) {
	a := newTestApp(t)
	r := setupTestRouter(t, a)
	taskID, err := a.SQLite.Tasks().CreateTask("HTTP task", "manual")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	body := bytes.NewBufferString(`{"task_id": ` + itoa(taskID) + `}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/start", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/start: code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	sessionID := int64(got["session_id"].(float64))
	row, err := a.SQLite.Timers().GetTimerSessionByID(sessionID)
	if err != nil {
		t.Fatalf("GetTimerSessionByID: %v", err)
	}
	if row.TaskID == nil || *row.TaskID != taskID {
		t.Errorf("task_id = %v, want %d", row.TaskID, taskID)
	}
}

// startTimerSessionLocked 经 timer.Operations 建立活动 session 并启动时钟。
// 调用方必须已经持有 App 写锁。
func startTimerSessionLocked(t *testing.T, a *app.App, habitID *int64, workDuration int64) int64 {
	t.Helper()
	res, err := a.Timer.Start(timer.StartInput{
		HabitID:      habitID,
		Mode:         "stopwatch",
		WorkDuration: workDuration,
	})
	if err != nil {
		t.Fatalf("timer.Start: %v", err)
	}
	return res.SessionID
}

// createTestHabit 建一个真实 habit（timer_sessions.habit_id 有外键约束）。
func createTestHabit(t *testing.T, a *app.App) int64 {
	t.Helper()
	setID, err := a.SQLite.HabitSets().Create("Test", "", "#000000")
	if err != nil {
		t.Fatalf("create habit set: %v", err)
	}
	habitID, err := a.SQLite.Habits().Create(setID, "Focus", 60, "#000000")
	if err != nil {
		t.Fatalf("create habit: %v", err)
	}
	return habitID
}
