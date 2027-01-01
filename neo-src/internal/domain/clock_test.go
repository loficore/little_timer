package domain

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestTodayStringOffsetArithmetic(t *testing.T) {
	tests := []struct {
		name   string
		offset int8
		want   string
	}{
		{name: "UTC-8", offset: -8, want: "2024-01-14"},
		{name: "UTC", offset: 0, want: "2024-01-15"},
		{name: "UTC+8", offset: 8, want: "2024-01-15"},
		{name: "boundary crosses into next date", offset: 8, want: "2024-01-16"},
	}
	times := []time.Time{
		time.Date(2024, time.January, 15, 0, 30, 0, 0, time.UTC),
		time.Date(2024, time.January, 15, 12, 0, 0, 0, time.UTC),
		time.Date(2024, time.January, 15, 0, 30, 0, 0, time.UTC),
		time.Date(2024, time.January, 15, 23, 30, 0, 0, time.UTC),
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previousNow := now
			now = func() time.Time { return times[i] }
			defer func() { now = previousNow }()

			got := TodayString(tt.offset)
			if got != tt.want {
				t.Errorf("offset %d: got %q, want %q", tt.offset, got, tt.want)
			}
		})
	}
}

// 小型断言辅助函数 —— 只用标准库，省去每行
// `if got != want { t.Errorf(...) }` 的噪音。

func mustEqual(t *testing.T, name string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %v, want %v", name, got, want)
	}
}

func mustTrue(t *testing.T, name string, got bool) {
	t.Helper()
	if !got {
		t.Errorf("%s: expected true", name)
	}
}

func mustFalse(t *testing.T, name string, got bool) {
	t.Helper()
	if got {
		t.Errorf("%s: expected false", name)
	}
}

// 常用配置构造函数。

func cfgCountdownOnly(durationSeconds uint64) ClockTaskConfig {
	return ClockTaskConfig{
		DefaultMode: CountdownMode,
		Countdown: CountdownConfig{
			DurationSeconds:     durationSeconds,
			Loop:                false,
			LoopIntervalSeconds: 0,
			LoopCount:           0,
		},
		Stopwatch: StopwatchConfig{
			MaxSeconds: 3600,
		},
	}
}

func cfgCountdownLoop(durationSeconds uint64, loopCount uint32, loopInterval uint64) ClockTaskConfig {
	return ClockTaskConfig{
		DefaultMode: CountdownMode,
		Countdown: CountdownConfig{
			DurationSeconds:     durationSeconds,
			Loop:                true,
			LoopIntervalSeconds: loopInterval,
			LoopCount:           loopCount,
		},
		Stopwatch: StopwatchConfig{
			MaxSeconds: 3600,
		},
	}
}

func cfgStopwatch(maxSeconds uint64) ClockTaskConfig {
	return ClockTaskConfig{
		DefaultMode: StopwatchMode,
		Countdown:   NewDefaultCountdownConfig(),
		Stopwatch: StopwatchConfig{
			MaxSeconds: maxSeconds,
		},
	}
}

// 倒计时测试。

func TestCountdownInit(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(60))
	defer m.Deinit()

	c := m.state.Countdown
	if c == nil {
		t.Fatal("expected non-nil Countdown after init")
	}
	mustEqual(t, "RemainingMs", c.RemainingMs, int64(60000))
	mustTrue(t, "IsPaused", c.IsPaused)
	mustFalse(t, "IsFinished", c.IsFinished)
}

func TestCountdownBasicTick(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(60))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 1000})

	c := m.state.Countdown
	mustEqual(t, "RemainingMs after 1s tick", c.RemainingMs, int64(59000))
	mustFalse(t, "IsFinished", c.IsFinished)
}

func TestCountdownPauseAndResume(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(10))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 5000}) // 已用 5s

	m.HandleEvent(UserPauseTimerEvent{})
	mustTrue(t, "IsPaused after pause", m.state.Countdown.IsPaused)

	beforePause := m.state.Countdown.RemainingMs
	m.HandleEvent(TickEvent{DeltaMs: 3000}) // 暂停期间被忽略
	mustEqual(t, "RemainingMs unchanged while paused", m.state.Countdown.RemainingMs, beforePause)

	m.HandleEvent(UserStartTimerEvent{})
	mustFalse(t, "IsPaused after resume", m.state.Countdown.IsPaused)
	m.HandleEvent(TickEvent{DeltaMs: 2000})
	mustEqual(t, "RemainingMs after resume + tick", m.state.Countdown.RemainingMs, beforePause-2000)
}

func TestCountdownCompletion(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(5))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 5000})

	mustTrue(t, "IsFinished", m.state.Countdown.IsFinished)
	mustEqual(t, "RemainingMs", m.state.Countdown.RemainingMs, int64(0))
}

func TestCountdownNeverGoesNegative(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(5))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 10000})

	mustEqual(t, "RemainingMs clamps to zero", m.state.Countdown.RemainingMs, int64(0))
	mustTrue(t, "IsFinished", m.state.Countdown.IsFinished)
}

func TestCountdownReset(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(30))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 10000})

	m.HandleEvent(UserResetTimerEvent{})

	c := m.state.Countdown
	mustEqual(t, "RemainingMs after reset", c.RemainingMs, int64(30000))
	mustTrue(t, "IsPaused after reset", c.IsPaused)
	mustFalse(t, "IsFinished after reset", c.IsFinished)
}

func TestCountdownLoopFiniteNoRest(t *testing.T) {
	m := NewClockManager(cfgCountdownLoop(5, 2, 0))
	defer m.Deinit()

	mustEqual(t, "initial LoopRemaining", m.state.Countdown.LoopRemaining, uint32(2))

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 5000})

	// 无休息间隔的循环：第 1 轮结束后立即以相同时长
	// 重置进入第 2 轮。
	mustEqual(t, "LoopRemaining after round 1", m.state.Countdown.LoopRemaining, uint32(1))
	mustFalse(t, "IsFinished mid-loop", m.state.Countdown.IsFinished)
	mustEqual(t, "RemainingMs reset for round 2", m.state.Countdown.RemainingMs, int64(5000))

	m.HandleEvent(TickEvent{DeltaMs: 5000}) // 第 2 轮完成
	mustTrue(t, "LoopCompleted after last round", m.state.Countdown.LoopCompleted)
}

func TestCountdownLoopFiniteWithRest(t *testing.T) {
	m := NewClockManager(cfgCountdownLoop(5, 2, 3))
	defer m.Deinit()

	mustEqual(t, "initial LoopRemaining", m.state.Countdown.LoopRemaining, uint32(2))

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 5000}) // 第 1 轮结束 → 开始休息

	mustEqual(t, "LoopRemaining after round 1", m.state.Countdown.LoopRemaining, uint32(1))
	mustFalse(t, "IsFinished during rest", m.state.Countdown.IsFinished)
	mustEqual(t, "RemainingMs during rest", m.state.Countdown.RemainingMs, int64(0))
	mustTrue(t, "InRest", m.state.Countdown.InRest)
	mustTrue(t, "state.InRest()", m.state.InRest())
	mustEqual(t, "GetRestRemainingTime", m.state.GetRestRemainingTime(), int64(3))

	m.HandleEvent(TickEvent{DeltaMs: 1500}) // 休息中
	mustTrue(t, "InRest mid-rest", m.state.Countdown.InRest)
	mustEqual(t, "GetRestRemainingTime mid-rest", m.state.GetRestRemainingTime(), int64(1))

	m.HandleEvent(TickEvent{DeltaMs: 1500}) // 休息完成 → 第 2 轮
	mustFalse(t, "InRest after rest", m.state.Countdown.InRest)
	mustEqual(t, "RemainingMs reset for round 2", m.state.Countdown.RemainingMs, int64(5000))
	mustEqual(t, "LoopRemaining", m.state.Countdown.LoopRemaining, uint32(1))
	mustFalse(t, "IsFinished in round 2", m.state.Countdown.IsFinished)

	m.HandleEvent(TickEvent{DeltaMs: 5000}) // 第 2 轮完成
	mustTrue(t, "LoopCompleted", m.state.Countdown.LoopCompleted)
	mustEqual(t, "RemainingMs", m.state.Countdown.RemainingMs, int64(0))
	mustTrue(t, "IsFinished", m.state.Countdown.IsFinished)
	mustFalse(t, "InRest after finish", m.state.Countdown.InRest)
}

func TestCountdownLoopInfinite(t *testing.T) {
	m := NewClockManager(cfgCountdownLoop(3, 0, 2))
	defer m.Deinit()

	mustEqual(t, "LoopRemaining infinite", m.state.Countdown.LoopRemaining, uint32(0))
	mustEqual(t, "GetLoopTotal infinite", m.state.GetLoopTotal(), uint32(0))

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 3000}) // 第 1 轮结束
	mustTrue(t, "InRest after round 1", m.state.Countdown.InRest)
	mustEqual(t, "LoopRemaining never decremented", m.state.Countdown.LoopRemaining, uint32(0))

	m.HandleEvent(TickEvent{DeltaMs: 2000}) // 休息结束
	mustFalse(t, "InRest after rest", m.state.Countdown.InRest)
	mustEqual(t, "RemainingMs reset", m.state.Countdown.RemainingMs, int64(3000))

	m.HandleEvent(TickEvent{DeltaMs: 3000}) // 第 2 轮结束
	mustTrue(t, "InRest after round 2", m.state.Countdown.InRest)
	mustEqual(t, "LoopRemaining still infinite", m.state.Countdown.LoopRemaining, uint32(0))
	mustFalse(t, "LoopCompleted never true", m.state.Countdown.LoopCompleted)

	m.HandleEvent(TickEvent{DeltaMs: 2000})
	mustFalse(t, "InRest", m.state.Countdown.InRest)
	mustEqual(t, "RemainingMs reset again", m.state.Countdown.RemainingMs, int64(3000))
}

func TestCountdownLoopQueryHelpers(t *testing.T) {
	m := NewClockManager(cfgCountdownLoop(5, 3, 2))
	defer m.Deinit()

	mustEqual(t, "GetLoopRemaining initial", m.state.GetLoopRemaining(), uint32(3))
	mustEqual(t, "GetLoopTotal initial", m.state.GetLoopTotal(), uint32(3))
	mustFalse(t, "InRest initial", m.state.InRest())
	mustEqual(t, "GetRestRemainingTime initial", m.state.GetRestRemainingTime(), int64(0))

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 5000})

	mustTrue(t, "InRest after round 1", m.state.InRest())
	mustEqual(t, "GetRestRemainingTime after round 1", m.state.GetRestRemainingTime(), int64(2))
	mustEqual(t, "GetLoopRemaining after round 1", m.state.GetLoopRemaining(), uint32(2))
	mustEqual(t, "GetLoopTotal unchanged", m.state.GetLoopTotal(), uint32(3))
}

// 正计时测试。

func TestStopwatchInit(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))
	defer m.Deinit()

	w := m.state.Stopwatch
	if w == nil {
		t.Fatal("expected non-nil Stopwatch after init")
	}
	mustEqual(t, "ElapsedMs", w.ElapsedMs, int64(0))
	mustTrue(t, "IsPaused", w.IsPaused)
}

func TestStopwatchBasicTick(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 1000})

	mustEqual(t, "ElapsedMs", m.state.Stopwatch.ElapsedMs, int64(1000))
	mustFalse(t, "IsFinished", m.state.Stopwatch.IsFinished)
}

func TestStopwatchReachesMax(t *testing.T) {
	m := NewClockManager(cfgStopwatch(5))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 5000})

	mustEqual(t, "ElapsedMs caps at MaxMs", m.state.Stopwatch.ElapsedMs, int64(5000))
	mustTrue(t, "IsFinished", m.state.Stopwatch.IsFinished)
}

func TestStopwatchCannotExceedMax(t *testing.T) {
	m := NewClockManager(cfgStopwatch(5))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 6000})

	mustEqual(t, "ElapsedMs clamps at MaxMs", m.state.Stopwatch.ElapsedMs, int64(5000))
}

func TestStopwatchReset(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 5000})
	m.HandleEvent(UserResetTimerEvent{})

	w := m.state.Stopwatch
	mustEqual(t, "ElapsedMs reset", w.ElapsedMs, int64(0))
	mustTrue(t, "IsPaused", w.IsPaused)
	mustFalse(t, "IsFinished cleared", w.IsFinished)
}

func TestStopwatchPauseIgnoresTicks(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 2000})

	m.HandleEvent(UserPauseTimerEvent{})
	mustTrue(t, "IsPaused", m.state.Stopwatch.IsPaused)

	before := m.state.Stopwatch.ElapsedMs
	m.HandleEvent(TickEvent{DeltaMs: 3000}) // 被忽略
	mustEqual(t, "ElapsedMs unchanged while paused", m.state.Stopwatch.ElapsedMs, before)
}

func TestStopwatchFinishedIgnoresFurtherTicks(t *testing.T) {
	m := NewClockManager(cfgStopwatch(5))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 5000})
	mustTrue(t, "IsFinished at cap", m.state.Stopwatch.IsFinished)

	m.HandleEvent(TickEvent{DeltaMs: 2000})
	mustEqual(t, "ElapsedMs does not grow past cap", m.state.Stopwatch.ElapsedMs, int64(5000))
	mustTrue(t, "IsFinished still true", m.state.Stopwatch.IsFinished)
}

// 模式切换测试。

func TestModeSwitchCountdownToStopwatch(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(60))
	defer m.Deinit()

	newCfg := cfgStopwatch(3600)
	m.HandleEvent(UserChangeConfigEvent{Config: newCfg})

	w := m.state.Stopwatch
	if w == nil {
		t.Fatal("expected non-nil Stopwatch after config change")
	}
	mustEqual(t, "ElapsedMs", w.ElapsedMs, int64(0))
}

func TestUserChangeModeUsesHardcodedDefaults(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(60))
	defer m.Deinit()

	m.HandleEvent(UserChangeModeEvent{Mode: StopwatchMode})
	mustEqual(t, "Stopwatch MaxMs uses 24h default",
		m.state.Stopwatch.MaxMs, int64(24*Hour*1000))
	mustEqual(t, "Stopwatch ElapsedMs", m.state.Stopwatch.ElapsedMs, int64(0))

	m.HandleEvent(UserChangeModeEvent{Mode: CountdownMode})
	mustEqual(t, "Countdown DurationMs uses 25m default",
		m.state.Countdown.DurationMs, uint64(25*Minute*1000))
}

func TestUserChangeConfigUpdatesInitialConfig(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(60))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 30000})

	newCfg := cfgCountdownOnly(120)
	m.HandleEvent(UserChangeConfigEvent{Config: newCfg})

	mustEqual(t, "RemainingMs after config change",
		m.state.Countdown.RemainingMs, int64(120000))

	// 复位后应回到新的初始配置（120 秒），
	// 而不是最初的 60 秒。
	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 10000})
	m.HandleEvent(UserResetTimerEvent{})

	mustEqual(t, "RemainingMs after reset uses new config",
		m.state.Countdown.RemainingMs, int64(120000))
}

// 状态查询测试。

func TestGetTimeInfoCountdown(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(100))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 23000})

	mustEqual(t, "GetTimeInfo countdown",
		m.Update().GetTimeInfo(), int64(77))
}

func TestGetTimeInfoStopwatch(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 42000})

	mustEqual(t, "GetTimeInfo stopwatch",
		m.Update().GetTimeInfo(), int64(42))
}

func TestIsPausedAndIsFinishedHelpers(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(10))
	defer m.Deinit()

	mustTrue(t, "IsPaused initial", m.state.IsPaused())
	mustFalse(t, "IsFinished initial", m.state.IsFinished())

	m.HandleEvent(UserStartTimerEvent{})
	mustFalse(t, "IsPaused after start", m.state.IsPaused())
}

// 边界条件测试。

func TestCountdownZeroSeconds(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(0))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 1})

	mustEqual(t, "RemainingMs", m.state.Countdown.RemainingMs, int64(0))
	mustTrue(t, "IsFinished", m.state.Countdown.IsFinished)
}

func TestStopwatchOneMillisecond(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 1})

	mustEqual(t, "ElapsedMs at 1ms granularity",
		m.state.Stopwatch.ElapsedMs, int64(1))
}

func TestManySmallTicksAccumulate(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(100))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	for i := 0; i < 10; i++ {
		m.HandleEvent(TickEvent{DeltaMs: 100})
	}

	mustEqual(t, "RemainingMs after 10x100ms ticks",
		m.state.Countdown.RemainingMs, int64(99000))
}

// Smoke 测试。

func TestCountdown25MinSingleTickDecrements(t *testing.T) {
	cfg := cfgCountdownOnly(25 * Minute)
	m := NewClockManager(cfg)
	defer m.Deinit()

	mustEqual(t, "RemainingMs initial 25 min",
		m.state.Countdown.RemainingMs, int64(25*Minute*1000))

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 60000})

	mustEqual(t, "RemainingMs after 60s tick",
		m.state.Countdown.RemainingMs, int64(24*Minute*1000))
}

func TestCountdownPauseBlocksTick(t *testing.T) {
	cfg := cfgCountdownOnly(25 * Minute)
	m := NewClockManager(cfg)
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(UserPauseTimerEvent{})
	before := m.state.Countdown.RemainingMs
	m.HandleEvent(TickEvent{DeltaMs: 60000})
	mustEqual(t, "Pause blocks ticks", m.state.Countdown.RemainingMs, before)
}

func TestCountdownResetClearsState(t *testing.T) {
	cfg := cfgCountdownOnly(25 * Minute)
	m := NewClockManager(cfg)
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 60000})
	m.HandleEvent(UserResetTimerEvent{})

	mustEqual(t, "RemainingMs after reset",
		m.state.Countdown.RemainingMs, int64(25*Minute*1000))
	mustTrue(t, "IsPaused after reset", m.state.Countdown.IsPaused)
}

func TestStopwatchStartTickIncrements(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 1000})

	mustEqual(t, "Stopwatch ElapsedMs (ms)", m.state.Stopwatch.ElapsedMs, int64(1000))
}

func TestStopwatchPauseBlocksTick(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(UserPauseTimerEvent{})
	before := m.state.Stopwatch.ElapsedMs
	m.HandleEvent(TickEvent{DeltaMs: 1000})
	mustEqual(t, "Stopwatch pause blocks tick", m.state.Stopwatch.ElapsedMs, before)
}

func TestModeSwitchResetsState(t *testing.T) {
	m := NewClockManager(cfgCountdownOnly(25 * Minute))
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(TickEvent{DeltaMs: 60000})
	mustEqual(t, "pre-switch RemainingMs",
		m.state.Countdown.RemainingMs, int64(24*Minute*1000))

	m.HandleEvent(UserChangeModeEvent{Mode: StopwatchMode})

	w := m.state.Stopwatch
	if w == nil {
		t.Fatal("expected non-nil Stopwatch after mode switch")
	}
	mustEqual(t, "Stopwatch ElapsedMs after switch", w.ElapsedMs, int64(0))
	mustEqual(t, "Stopwatch MaxMs after switch", w.MaxMs, int64(24*Hour*1000))
	mustTrue(t, "Stopwatch IsPaused after switch", w.IsPaused)
}

// 事件总线测试 —— 覆盖基于 channel 的派发路径。

func TestRunReadsFromEventChannel(t *testing.T) {
	m := NewClockManager(cfgStopwatch(3600))

	m.events = make(chan ClockEvent, 4)

	done := make(chan error, 1)
	go func() { done <- m.Run(context.Background(), m.events) }()

	m.events <- UserStartTimerEvent{}
	m.events <- TickEvent{DeltaMs: 100}
	m.events <- TickEvent{DeltaMs: 100}

	close(m.events)
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	if got := m.state.Stopwatch.ElapsedMs; got != int64(200) {
		t.Fatalf("channel-driven ticks: got ElapsedMs=%d, want 200", got)
	}
}

// 计时快照测试 —— 暂停冻结与未启动归零。

func TestElapsedFrozenWhilePaused(t *testing.T) {
	m := NewClockManager(NewDefaultClockTaskConfig())
	defer m.Deinit()
	m.HandleEvent(UserStartTimerEvent{})
	m.HandleEvent(UserPauseTimerEvent{})
	// 暂停后经过真实时间，elapsed 必须冻结在暂停点
	got := m.Update().GetElapsedSeconds()
	if got < 0 || got > 1 {
		t.Fatalf("elapsed while paused = %d, want frozen value in [0,1]", got)
	}
}

func TestElapsedZeroBeforeStart(t *testing.T) {
	m := NewClockManager(NewDefaultClockTaskConfig())
	defer m.Deinit()
	if got := m.Update().GetElapsedSeconds(); got != 0 {
		t.Fatalf("elapsed before start = %d, want 0", got)
	}
}

// TestElapsedDoesNotGrowWhilePaused 把墙钟往前推，验证暂停后 elapsed 真的
// 冻结在暂停点 —— 旧实现 (now-start-paused)/1000 会继续增长到 100。
func TestElapsedDoesNotGrowWhilePaused(t *testing.T) {
	m := NewClockManager(NewDefaultClockTaskConfig())
	defer m.Deinit()

	m.HandleEvent(UserStartTimerEvent{})
	// 模拟「已运行 50 秒」：把启动墙钟回溯 50 秒。
	m.state.Countdown.StartTimeMs = NowMs() - 50_000
	m.HandleEvent(UserPauseTimerEvent{}) // ElapsedAtPause ≈ 50000

	// 模拟暂停之后又过了 50 秒墙钟（不改动 ElapsedAtPause）。
	m.state.Countdown.StartTimeMs -= 50_000

	got := m.Update().GetElapsedSeconds()
	if got < 49 || got > 51 {
		t.Fatalf("elapsed while paused = %d, want frozen near 50", got)
	}
	// 剩余秒数同样基于冻结的 elapsed 推导。
	if r := m.Update().GetRemainingSeconds(); r < 25*60-52 || r > 25*60-48 {
		t.Fatalf("remaining while paused = %d, want near %d", r, 25*60-50)
	}
}

// TestElapsedFrozenAfterFinish 保证 UserFinishTimerEvent 冻结时把当时的
// 已用时间记进 ElapsedAtPause —— 否则按暂停冻结语义，结束后的 elapsed
// 会读成 0。
func TestElapsedFrozenAfterFinish(t *testing.T) {
	t.Run("countdown", func(t *testing.T) {
		m := NewClockManager(NewDefaultClockTaskConfig())
		defer m.Deinit()

		m.HandleEvent(UserStartTimerEvent{})
		m.state.Countdown.StartTimeMs = NowMs() - 30_000 // 已运行 30 秒
		m.HandleEvent(UserFinishTimerEvent{})

		got := m.Update().GetElapsedSeconds()
		if got < 29 || got > 31 {
			t.Fatalf("elapsed after finish = %d, want frozen near 30", got)
		}
	})

	t.Run("stopwatch", func(t *testing.T) {
		m := NewClockManager(cfgStopwatch(3600))
		defer m.Deinit()

		m.HandleEvent(UserStartTimerEvent{})
		m.state.Stopwatch.StartTimeMs = NowMs() - 42_000
		m.HandleEvent(UserFinishTimerEvent{})

		got := m.Update().GetElapsedSeconds()
		if got < 41 || got > 43 {
			t.Fatalf("elapsed after finish = %d, want frozen near 42", got)
		}
	})
}

// TestRemainingClampedAfterFirstRound 保证循环倒计时走过一轮后
// GetRemainingSeconds 夹到 0 而不是负数（elapsed 是墙钟口径，只对第一轮准）。
func TestRemainingClampedAfterFirstRound(t *testing.T) {
	m := NewClockManager(cfgCountdownLoop(10, 0, 0)) // 无限循环、无休息
	defer m.Deinit()
	m.HandleEvent(UserStartTimerEvent{})

	// 走完第一轮：Tick 重置 RemainingMs 并进入下一轮。
	m.HandleEvent(TickEvent{DeltaMs: 10_000})
	// 把启动墙钟回溯 20 秒：模拟「已用时间超过一轮」。
	m.state.Countdown.StartTimeMs = NowMs() - 20_000

	if r := m.Update().GetRemainingSeconds(); r != 0 {
		t.Fatalf("remaining after first round = %d, want 0 (never negative)", r)
	}
}

// TestElapsedFrozenAfterNaturalFinish 保证 Tick 自然结束（倒计时走完 /
// 正计时到 MaxMs）同样冻结 elapsed，与 UserFinishTimerEvent 路径一致。
func TestElapsedFrozenAfterNaturalFinish(t *testing.T) {
	t.Run("countdown", func(t *testing.T) {
		m := NewClockManager(cfgCountdownOnly(10))
		defer m.Deinit()
		m.HandleEvent(UserStartTimerEvent{})
		m.state.Countdown.StartTimeMs = NowMs() - 5_000 // 已运行约 5 秒

		m.HandleEvent(TickEvent{DeltaMs: 10_000}) // 倒计时自然走完
		if !m.Update().IsFinished() {
			t.Fatal("countdown should be finished after tick")
		}

		before := m.Update().GetElapsedSeconds()
		if before < 4 || before > 6 {
			t.Fatalf("elapsed after natural finish = %d, want frozen near 5", before)
		}
		// 结束后墙钟继续走（把启动时刻再往前拨 10 秒）：elapsed 必须不变。
		m.state.Countdown.StartTimeMs -= 10_000
		if after := m.Update().GetElapsedSeconds(); after != before {
			t.Fatalf("elapsed grew after natural finish: before=%d after=%d", before, after)
		}
		if r := m.Update().GetRemainingSeconds(); r != 0 {
			t.Fatalf("remaining after natural finish = %d, want 0", r)
		}
	})

	t.Run("stopwatch", func(t *testing.T) {
		m := NewClockManager(cfgStopwatch(10))
		defer m.Deinit()
		m.HandleEvent(UserStartTimerEvent{})
		m.state.Stopwatch.StartTimeMs = NowMs() - 3_000 // 已运行约 3 秒

		m.HandleEvent(TickEvent{DeltaMs: 10_000}) // 到达 MaxMs 自然结束
		if !m.Update().IsFinished() {
			t.Fatal("stopwatch should be finished after reaching max")
		}

		before := m.Update().GetElapsedSeconds()
		if before < 2 || before > 4 {
			t.Fatalf("elapsed after natural finish = %d, want frozen near 3", before)
		}
		m.state.Stopwatch.StartTimeMs -= 10_000
		if after := m.Update().GetElapsedSeconds(); after != before {
			t.Fatalf("elapsed grew after natural finish: before=%d after=%d", before, after)
		}
	})
}

// TestUpdate_ReturnsSnapshotNotInternalState 保证 Update() 交给调用方的是
// 一份快照，而不是内部状态本身 —— 否则 HTTP 层与计时 goroutine 会并发
// 读写同一份 ClockState（数据竞态）。
func TestUpdate_ReturnsSnapshotNotInternalState(t *testing.T) {
	m := NewClockManager(ClockTaskConfig{
		Countdown: CountdownConfig{DurationSeconds: 25 * Minute},
		Stopwatch: StopwatchConfig{MaxSeconds: 24 * Hour},
	})
	defer m.Deinit()

	s := m.Update()
	if s.Countdown == nil {
		t.Fatal("expected non-nil countdown state")
	}
	s.Countdown.RemainingMs = 999 // 改快照
	if m.Update().Countdown.RemainingMs == 999 {
		t.Fatal("Update 把内部状态交给了调用方（数据竞态）")
	}
}
