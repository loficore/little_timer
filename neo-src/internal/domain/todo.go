package domain

import "time"

// Project 是一行 `projects`（v13 待办项目/清单）。
type Project struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Color      string     `json:"color"`
	OrderIndex int64      `json:"order_index"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	Version    int64      `json:"version"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// Tag 是一行 `tags`（v13 待办标签）。
type Tag struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Color     string    `json:"color"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
}
