// Package storage —— settings 行 CRUD。
//
// 覆盖 SaveSettings / LoadSettings 往返。备份配置的加密放在
// internal/storage/backup，本文件专注纯 settings 行。
package storage

import (
	"database/sql"
	"errors"
	"fmt"

	"little-timer/internal/domain"
)

// CrudError 表示设置项 CRUD 操作可能返回的存储层错误。
type CrudError string

const (
	ErrSettingsNotFound   CrudError = "settings not found"
	ErrSettingsSaveFailed CrudError = "settings save failed"
	ErrQueryFailed        CrudError = "query failed"
	ErrCrudNoDatabase     CrudError = "database open failed"
)

func (e CrudError) Error() string { return string(e) }

// SettingsRow 表示 settings 表中的一行底层数据。
type SettingsRow struct {
	// ID 是设置行的固定主键。
	ID int64
	// Timezone 是用户时区偏移。
	Timezone int8
	// Language 是界面语言代码。
	Language string
	// DefaultMode 是默认计时模式。
	DefaultMode string
	// ThemeMode 是界面主题模式。
	ThemeMode string
	// Wallpaper 是壁纸标识或路径。
	Wallpaper string
	// DurationSeconds 是默认倒计时秒数。
	DurationSeconds int64
	// CountdownLoop 表示是否启用循环倒计时。
	CountdownLoop bool
	// CountdownLoopCount 是循环总次数，0 表示无限循环。
	CountdownLoopCount int64
	// CountdownLoopInterval 是循环间隔秒数。
	CountdownLoopInterval int64
	// StopwatchMaxSeconds 是正计时最大秒数。
	StopwatchMaxSeconds int64
	// LogLevel 是日志级别。
	LogLevel string
	// LogEnableTimestamp 表示日志是否包含时间戳。
	LogEnableTimestamp bool
	// LogTickInterval 是计时日志输出间隔。
	LogTickInterval int64
}

// CrudManager 持有 settings 表读写的 *sql.DB 句柄。
type CrudManager struct {
	db *sql.DB
}

// NewCrudManager 构造一个空的 CrudManager，调用方需在之后通过 SetDB 注入数据库句柄。
func NewCrudManager() *CrudManager {
	return &CrudManager{}
}

// SetDB 为 CrudManager 注入 *sql.DB 句柄。
func (c *CrudManager) SetDB(db *sql.DB) { c.db = db }

// saveSettingsSQL 是 settings 行的 UPSERT 语句。
//
// 必须用 `ON CONFLICT(id) DO UPDATE` 而不是 `INSERT OR REPLACE`:REPLACE 的语义是
// 删旧行再插新行,列清单之外的列(updated_at 或未来新增列)会退回建表
// DEFAULT。DO UPDATE 只碰本函数负责的列,其余列原样保留。
const saveSettingsSQL = `INSERT INTO settings (id, timezone, language, default_mode, theme_mode, wallpaper, duration_seconds, countdown_loop, countdown_loop_count, countdown_loop_interval, stopwatch_max_seconds, log_level, log_enable_timestamp, log_tick_interval, auth_enabled, auth_token) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  timezone                = excluded.timezone,
  language                = excluded.language,
  default_mode            = excluded.default_mode,
  theme_mode              = excluded.theme_mode,
  wallpaper               = excluded.wallpaper,
  duration_seconds        = excluded.duration_seconds,
  countdown_loop          = excluded.countdown_loop,
  countdown_loop_count    = excluded.countdown_loop_count,
  countdown_loop_interval = excluded.countdown_loop_interval,
  stopwatch_max_seconds   = excluded.stopwatch_max_seconds,
  log_level               = excluded.log_level,
  log_enable_timestamp    = excluded.log_enable_timestamp,
  log_tick_interval       = excluded.log_tick_interval,
  auth_enabled            = excluded.auth_enabled,
  auth_token              = excluded.auth_token,
  updated_at              = CURRENT_TIMESTAMP;`

// SaveSettings 将 SettingsConfig 持久化到 settings 表的单行记录中。
//
// 布尔列以 INTEGER 0/1 存储；我们显式写入 0/1。
func (c *CrudManager) SaveSettings(config domain.SettingsConfig) error {
	if c.db == nil {
		return ErrCrudNoDatabase
	}

	defaultModeStr := config.Basic.DefaultMode.String()
	themeMode := config.Basic.ThemeMode
	if themeMode == "" {
		themeMode = "dark" // 与 schema DEFAULT 'dark' 一致
	}
	logLevel := config.Logging.Level
	if logLevel == "" {
		logLevel = "INFO"
	}
	lang := config.Basic.Language
	if lang == "" {
		lang = "ZH"
	}

	_, err := c.db.Exec(saveSettingsSQL,
		config.Basic.Timezone,
		lang,
		defaultModeStr,
		themeMode,
		config.Basic.Wallpaper,
		int64(config.ClockDefaults.Countdown.DurationSeconds),
		domain.BoolToInt(config.ClockDefaults.Countdown.Loop),
		int64(config.ClockDefaults.Countdown.LoopCount),
		int64(config.ClockDefaults.Countdown.LoopIntervalSeconds),
		int64(config.ClockDefaults.Stopwatch.MaxSeconds),
		logLevel,
		domain.BoolToInt(config.Logging.EnableTimestamp),
		config.Logging.TickIntervalMs,
		domain.BoolToInt(config.Auth.AuthEnabled),
		config.Auth.AuthToken,
	)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSettingsSaveFailed, err)
	}
	return nil
}

// LoadSettings 读取 settings 行并返回填充好的 SettingsConfig。
//
// 无行时返回 NewDefaultSettingsConfig() 而非零值 —— 对只读字段的消费者
// 效果相同，对忘记套默认值的调用方也更安全。
const settingsSelectSQL = `SELECT timezone, language, default_mode, theme_mode, COALESCE(wallpaper, ''), duration_seconds, countdown_loop, countdown_loop_count, countdown_loop_interval, stopwatch_max_seconds, log_level, log_enable_timestamp, log_tick_interval, auth_enabled, auth_token FROM settings WHERE id = 1;`

const settingsSelectWithIDSQL = `SELECT id, timezone, language, default_mode, theme_mode, COALESCE(wallpaper, ''), duration_seconds, countdown_loop, countdown_loop_count, countdown_loop_interval, stopwatch_max_seconds, log_level, log_enable_timestamp, log_tick_interval FROM settings WHERE id = 1;`

func (c *CrudManager) LoadSettings() (domain.SettingsConfig, error) {
	if c.db == nil {
		return domain.SettingsConfig{}, ErrCrudNoDatabase
	}

	var (
		timezone              int64
		language              string
		defaultModeStr        string
		themeMode             string
		wallpaper             string
		durationSeconds       int64
		countdownLoop         bool
		countdownLoopCount    int64
		countdownLoopInterval int64
		stopwatchMaxSeconds   int64
		logLevel              string
		logEnableTimestamp    bool
		logTickInterval       int64
		authEnabled           bool
		authToken             string
	)
	err := c.db.QueryRow(settingsSelectSQL).Scan(
		&timezone, &language, &defaultModeStr, &themeMode, &wallpaper,
		&durationSeconds, &countdownLoop, &countdownLoopCount,
		&countdownLoopInterval, &stopwatchMaxSeconds, &logLevel,
		&logEnableTimestamp, &logTickInterval,
		&authEnabled, &authToken,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.NewDefaultSettingsConfig(), nil
		}
		return domain.SettingsConfig{}, fmt.Errorf("%w: %w", ErrQueryFailed, err)
	}

	return domain.SettingsConfig{
		Basic: domain.SettingsBasic{
			Timezone:    int8(timezone),
			Language:    language,
			DefaultMode: domain.ParseDefaultMode(defaultModeStr),
			ThemeMode:   themeMode,
			Wallpaper:   wallpaper,
		},
		ClockDefaults: domain.ClockTaskConfig{
			Countdown: domain.CountdownConfig{
				DurationSeconds:     uint64(durationSeconds),
				Loop:                countdownLoop,
				LoopCount:           uint32(countdownLoopCount),
				LoopIntervalSeconds: uint64(countdownLoopInterval),
			},
			Stopwatch: domain.StopwatchConfig{
				MaxSeconds: uint64(stopwatchMaxSeconds),
			},
		},
		Logging: domain.SettingsLogging{
			Level:           logLevel,
			EnableTimestamp: logEnableTimestamp,
			TickIntervalMs:  logTickInterval,
		},
		Auth: domain.SettingsAuth{
			AuthEnabled: authEnabled,
			AuthToken:   authToken,
		},
	}, nil
}

// LoadSettingsRow 返回 settings 行的原始结构体视图。
func (c *CrudManager) LoadSettingsRow() (SettingsRow, error) {
	if c.db == nil {
		return SettingsRow{}, ErrCrudNoDatabase
	}

	var row SettingsRow
	err := c.db.QueryRow(settingsSelectWithIDSQL).Scan(
		&row.ID, &row.Timezone, &row.Language, &row.DefaultMode,
		&row.ThemeMode, &row.Wallpaper, &row.DurationSeconds,
		&row.CountdownLoop, &row.CountdownLoopCount,
		&row.CountdownLoopInterval, &row.StopwatchMaxSeconds,
		&row.LogLevel, &row.LogEnableTimestamp, &row.LogTickInterval,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return SettingsRow{}, ErrSettingsNotFound
		}
		return SettingsRow{}, fmt.Errorf("%w: %w", ErrQueryFailed, err)
	}
	return row, nil
}
