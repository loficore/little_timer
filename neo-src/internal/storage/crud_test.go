package storage

import (
	"testing"

	"little-timer/internal/domain"
)

// TestSaveSettingsUpdatesExistingRow 验证 SaveSettings 在 v13 settings 表上
// 走 ON CONFLICT(id) DO UPDATE，仍保持单行且值正确写入（不新增/丢失行）。
func TestSaveSettingsUpdatesExistingRow(t *testing.T) {
	m := openTempSqlite(t)

	cfg := domain.NewDefaultSettingsConfig()
	cfg.Basic.ThemeMode = "light"
	cfg.Basic.Language = "EN"
	if err := m.SaveSettings(cfg); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	var count int
	if err := m.DB().QueryRow(`SELECT COUNT(*) FROM settings;`).Scan(&count); err != nil {
		t.Fatalf("count settings: %v", err)
	}
	if count != 1 {
		t.Errorf("settings row count = %d, want 1", count)
	}
	got, err := m.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if got.Basic.ThemeMode != "light" || got.Basic.Language != "EN" {
		t.Errorf("settings not persisted: theme=%q lang=%q", got.Basic.ThemeMode, got.Basic.Language)
	}
}
