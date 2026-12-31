// Package recurrence 实现 RRULE 子集的解析与日期推进。
//
// 纯函数、无 IO：不访问数据库、不读时钟，所有时间判断由调用方传入的
// after 与 loc 决定。
package recurrence

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 支持的 FREQ 取值。
const (
	FreqDaily   = "DAILY"
	FreqWeekly  = "WEEKLY"
	FreqMonthly = "MONTHLY"
	FreqYearly  = "YEARLY"
)

// ErrEmpty 表示规则字符串为空（调用方通常将其视为「未设置重复」）。
var ErrEmpty = errors.New("recurrence: empty rule")

// maxPeriods 是周期推进的迭代上限，避免畸形规则导致死循环。
const maxPeriods = 10000

// Rule 是 RRULE 子集的解析结果。
type Rule struct {
	Freq       string // DAILY | WEEKLY | MONTHLY | YEARLY
	Interval   int    // >=1，默认 1
	ByDay      []time.Weekday
	ByMonthDay []int
	Count      int        // 0=无限
	Until      *time.Time // 本地日 00:00（按 Year/Month/Day 作为日历日比较）
}

var weekdayNames = map[string]time.Weekday{
	"SU": time.Sunday,
	"MO": time.Monday,
	"TU": time.Tuesday,
	"WE": time.Wednesday,
	"TH": time.Thursday,
	"FR": time.Friday,
	"SA": time.Saturday,
}

// Parse 解析分号分隔的 KEY=VALUE 规则串。
//
// 支持 FREQ、INTERVAL、BYDAY（MO..SU）、BYMONTHDAY（1..31）、COUNT、
// UNTIL（YYYY-MM-DD）。空串返回 (Rule{}, ErrEmpty)；未知 key 或非法值返回
// 非 nil error。FREQ 必须出现。
func Parse(rule string) (Rule, error) {
	trimmed := strings.TrimSpace(rule)
	if trimmed == "" {
		return Rule{}, ErrEmpty
	}

	r := Rule{Interval: 1}
	sawFreq := false

	for _, part := range strings.Split(trimmed, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			return Rule{}, fmt.Errorf("recurrence: invalid part %q", part)
		}
		key = strings.ToUpper(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		if key == "" || val == "" {
			return Rule{}, fmt.Errorf("recurrence: invalid part %q", part)
		}

		switch key {
		case "FREQ":
			switch strings.ToUpper(val) {
			case FreqDaily, FreqWeekly, FreqMonthly, FreqYearly:
				r.Freq = strings.ToUpper(val)
				sawFreq = true
			default:
				return Rule{}, fmt.Errorf("recurrence: invalid FREQ %q", val)
			}
		case "INTERVAL":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 {
				return Rule{}, fmt.Errorf("recurrence: invalid INTERVAL %q", val)
			}
			r.Interval = n
		case "BYDAY":
			days, err := parseByDay(val)
			if err != nil {
				return Rule{}, err
			}
			r.ByDay = days
		case "BYMONTHDAY":
			days, err := parseByMonthDay(val)
			if err != nil {
				return Rule{}, err
			}
			r.ByMonthDay = days
		case "COUNT":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return Rule{}, fmt.Errorf("recurrence: invalid COUNT %q", val)
			}
			r.Count = n
		case "UNTIL":
			t, err := time.Parse("2006-01-02", val)
			if err != nil {
				return Rule{}, fmt.Errorf("recurrence: invalid UNTIL %q", val)
			}
			r.Until = &t
		default:
			return Rule{}, fmt.Errorf("recurrence: unknown key %q", key)
		}
	}

	if !sawFreq {
		return Rule{}, fmt.Errorf("recurrence: missing FREQ")
	}
	return r, nil
}

func parseByDay(val string) ([]time.Weekday, error) {
	var out []time.Weekday
	seen := map[time.Weekday]bool{}
	for _, item := range strings.Split(val, ",") {
		item = strings.ToUpper(strings.TrimSpace(item))
		wd, ok := weekdayNames[item]
		if !ok {
			return nil, fmt.Errorf("recurrence: invalid BYDAY item %q", item)
		}
		if !seen[wd] {
			seen[wd] = true
			out = append(out, wd)
		}
	}
	return out, nil
}

func parseByMonthDay(val string) ([]int, error) {
	var out []int
	seen := map[int]bool{}
	for _, item := range strings.Split(val, ",") {
		item = strings.TrimSpace(item)
		n, err := strconv.Atoi(item)
		if err != nil || n < 1 || n > 31 {
			return nil, fmt.Errorf("recurrence: invalid BYMONTHDAY item %q", item)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, nil
}

// dateOnly 取 t 所在时区的日历日，表示成 UTC 零点，用于纯日期运算，
// 避免夏令时导致的日期漂移。
func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// NextAfter 返回严格晚于 after（只比较日期）且满足 r 的最早日期；
// 返回的 time 使用 after 在 loc 下的时分秒/纳秒与 loc 时区。
//
// 若规则需要 COUNT 截断，由调用方按系列已有行数判断；本函数只处理日期
// 推进与 UNTIL。超过 UNTIL 或无法推进时返回 (time.Time{}, false)。
func NextAfter(r Rule, after time.Time, loc *time.Location) (time.Time, bool) {
	if loc == nil {
		loc = after.Location()
	}
	interval := r.Interval
	if interval < 1 {
		interval = 1
	}

	a := after.In(loc)
	anchor := dateOnly(a)

	var until time.Time
	hasUntil := r.Until != nil
	if hasUntil {
		until = dateOnly(*r.Until)
	}

	var (
		cand  time.Time
		found bool
	)
	switch r.Freq {
	case FreqDaily:
		cand, found = anchor.AddDate(0, 0, interval), true
	case FreqWeekly:
		cand, found = nextWeekly(anchor, r.ByDay, interval, until, hasUntil)
	case FreqMonthly:
		cand, found = nextMonthly(anchor, r.ByMonthDay, interval, until, hasUntil)
	case FreqYearly:
		cand, found = nextYearly(anchor, interval, until, hasUntil)
	default:
		return time.Time{}, false
	}
	if !found {
		return time.Time{}, false
	}
	if hasUntil && cand.After(until) {
		return time.Time{}, false
	}

	y, m, d := cand.Date()
	return time.Date(y, m, d, a.Hour(), a.Minute(), a.Second(), a.Nanosecond(), loc), true
}

// nextWeekly 以 anchor 所在周（周一为一周之始）为锚，按 interval 周推进。
func nextWeekly(anchor time.Time, byDay []time.Weekday, interval int, until time.Time, hasUntil bool) (time.Time, bool) {
	allowed := byDay
	if len(allowed) == 0 {
		allowed = []time.Weekday{anchor.Weekday()}
	}
	set := map[time.Weekday]bool{}
	for _, wd := range allowed {
		set[wd] = true
	}

	offset := (int(anchor.Weekday()) + 6) % 7 // 周一=0 ... 周日=6
	weekStart := anchor.AddDate(0, 0, -offset)

	for k := 0; k < maxPeriods; k++ {
		ws := weekStart.AddDate(0, 0, k*interval*7)
		if hasUntil && ws.After(until) {
			return time.Time{}, false
		}
		for d := 0; d < 7; d++ {
			wd := time.Weekday((int(time.Monday) + d) % 7)
			if !set[wd] {
				continue
			}
			cand := ws.AddDate(0, 0, d)
			if !cand.After(anchor) {
				continue
			}
			if hasUntil && cand.After(until) {
				return time.Time{}, false
			}
			return cand, true
		}
	}
	return time.Time{}, false
}

// nextMonthly 以 anchor 所在月为锚，按 interval 个月推进；指定日在当月
// 不存在时跳过该月。
func nextMonthly(anchor time.Time, byMonthDay []int, interval int, until time.Time, hasUntil bool) (time.Time, bool) {
	days := append([]int(nil), byMonthDay...)
	if len(days) == 0 {
		days = []int{anchor.Day()}
	}
	sort.Ints(days)

	firstOfMonth := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, time.UTC)
	for k := 0; k < maxPeriods; k++ {
		m := firstOfMonth.AddDate(0, k*interval, 0)
		if hasUntil && m.After(until) {
			return time.Time{}, false
		}
		y, mo, _ := m.Date()
		dim := daysInMonth(y, mo)
		for _, d := range days {
			if d > dim {
				continue
			}
			cand := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
			if !cand.After(anchor) {
				continue
			}
			if hasUntil && cand.After(until) {
				return time.Time{}, false
			}
			return cand, true
		}
	}
	return time.Time{}, false
}

// nextYearly 以 anchor 的月日为锚，按 interval 年推进；2 月 29 日等不存在
// 的日期跳过该年（如 2024-02-29 -> 2028-02-29）。
func nextYearly(anchor time.Time, interval int, until time.Time, hasUntil bool) (time.Time, bool) {
	for k := 0; k < maxPeriods; k++ {
		y := anchor.Year() + k*interval
		if hasUntil && y > until.Year() {
			return time.Time{}, false
		}
		if anchor.Day() > daysInMonth(y, anchor.Month()) {
			continue
		}
		cand := time.Date(y, anchor.Month(), anchor.Day(), 0, 0, 0, 0, time.UTC)
		if !cand.After(anchor) {
			continue
		}
		if hasUntil && cand.After(until) {
			return time.Time{}, false
		}
		return cand, true
	}
	return time.Time{}, false
}
