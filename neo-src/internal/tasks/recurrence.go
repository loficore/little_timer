package tasks

import (
	"errors"
	"strings"
	"time"

	"little-timer/internal/domain"
	"little-timer/internal/recurrence"
	"little-timer/internal/storage"
)

// defaultRecurrenceTZName 是重复任务日期推进的默认时区（与 settings 默认值一致）。
const defaultRecurrenceTZName = "Asia/Shanghai"

func defaultRecurrenceLocation() *time.Location {
	if loc, err := time.LoadLocation(defaultRecurrenceTZName); err == nil {
		return loc
	}
	return time.FixedZone("", 8*3600)
}

// SetLocation 设置重复任务日期计算所用时区；nil 表示忽略（保留当前值）。
func (o *Operations) SetLocation(loc *time.Location) {
	if loc != nil {
		o.loc = loc
	}
}

// Location 返回当前用于重复任务日期计算的时区。
func (o *Operations) Location() *time.Location {
	if o.loc != nil {
		return o.loc
	}
	return defaultRecurrenceLocation()
}

// effectiveParentID 返回本次 PATCH 生效后的 parent_id（用于子任务重复校验）。
func effectiveParentID(old *domain.TaskRow, patch UpdatePatch) *int64 {
	if patch.ClearParentID {
		return nil
	}
	if patch.ParentID != nil {
		return patch.ParentID
	}
	if old != nil {
		return old.ParentID
	}
	return nil
}

// effectiveRecurrenceRule 返回本次 PATCH 生效后的重复规则串。
func effectiveRecurrenceRule(old *domain.TaskRow, patch UpdatePatch) string {
	if patch.ClearRecurrenceRule {
		return ""
	}
	if patch.RecurrenceRule != nil {
		return strings.TrimSpace(*patch.RecurrenceRule)
	}
	if old == nil {
		return ""
	}
	return strings.TrimSpace(old.RecurrenceRule)
}

// buildNextRecurrence 根据旧任务与本次 PATCH 计算下一实例字段。
//
// 返回 nil 表示无需生成（未设置规则 / 超过 COUNT / 超过 UNTIL）。
func (o *Operations) buildNextRecurrence(old *domain.TaskRow, patch UpdatePatch) (*storage.RecurrenceNext, error) {
	ruleStr := effectiveRecurrenceRule(old, patch)
	if ruleStr == "" {
		return nil, nil
	}
	rule, err := recurrence.Parse(ruleStr)
	if err != nil {
		if errors.Is(err, recurrence.ErrEmpty) {
			return nil, nil
		}
		return nil, ErrInvalidRecurrence
	}
	loc := o.Location()

	// 有效字段（同一次 PATCH 可能同时修改排期/截止/计数等）。
	schedStart := old.ScheduledStart
	if patch.ClearScheduledStart {
		schedStart = nil
	} else if patch.ScheduledStart != nil {
		schedStart = patch.ScheduledStart
	}
	schedEnd := old.ScheduledEnd
	if patch.ClearScheduledEnd {
		schedEnd = nil
	} else if patch.ScheduledEnd != nil {
		schedEnd = patch.ScheduledEnd
	}
	due := old.DueDate
	if patch.ClearDueDate {
		due = nil
	} else if patch.DueDate != nil {
		due = patch.DueDate
	}
	count := old.RecurrenceCount
	if patch.RecurrenceCount != nil {
		count = *patch.RecurrenceCount
	}
	if count == 0 && rule.Count > 0 {
		count = rule.Count
	}
	until := old.RecurrenceUntil
	if patch.ClearRecurrenceUntil {
		until = nil
	} else if patch.RecurrenceUntil != nil {
		until = patch.RecurrenceUntil
	}

	// 主锚点：scheduled_start 优先，其次 due_date，否则当天（按 loc）。
	var anchor time.Time
	if schedStart != nil {
		anchor = time.Unix(*schedStart, 0).In(loc)
	} else if due != nil {
		if parsed, perr := time.ParseInLocation("2006-01-02", strings.TrimSpace(*due), loc); perr == nil {
			anchor = parsed
		} else {
			anchor = time.Now().In(loc)
		}
	} else {
		anchor = time.Now().In(loc)
	}

	nextDate, ok := recurrence.NextAfter(rule, anchor, loc)
	if !ok {
		return nil, nil
	}

	// recurrence_until 列（按日历日 Y/M/D 比较）。
	if until != nil {
		if ut, perr := time.Parse("2006-01-02", strings.TrimSpace(*until)); perr == nil {
			ny, nm, nd := nextDate.Date()
			uy, um, ud := ut.Date()
			if dateAfterYMD(ny, nm, nd, uy, um, ud) {
				return nil, nil
			}
		}
	}

	seriesID := old.ID
	if old.RecurrenceSeriesID != nil {
		seriesID = *old.RecurrenceSeriesID
	}
	if count > 0 {
		cnt, cerr := o.store.CountSeries(seriesID)
		if cerr != nil {
			return nil, cerr
		}
		if cnt >= count {
			return nil, nil
		}
	}

	// 排期平移（保持时长）与截止日同步推进。
	var nextStart, nextEnd *int64
	if schedStart != nil {
		ns := nextDate.Unix()
		nextStart = &ns
		if schedEnd != nil {
			dur := *schedEnd - *schedStart
			ne := ns + dur
			nextEnd = &ne
		}
	}
	var nextDue *string
	if due != nil {
		if od, perr := time.Parse("2006-01-02", strings.TrimSpace(*due)); perr == nil {
			ay, am, ad := anchor.Date()
			ny, nm, nd := nextDate.Date()
			delta := int(time.Date(ny, nm, nd, 0, 0, 0, 0, time.UTC).Sub(
				time.Date(ay, am, ad, 0, 0, 0, 0, time.UTC)).Hours() / 24)
			d := od.AddDate(0, 0, delta).Format("2006-01-02")
			nextDue = &d
		}
	}

	// 标签：本次 PATCH 改了标签用新集合，否则复制旧任务标签名。
	var tagNames []string
	if patch.Tags != nil {
		tagNames = make([]string, len(*patch.Tags))
		copy(tagNames, *patch.Tags)
	} else if patch.ClearTags {
		tagNames = make([]string, 0)
	} else {
		oldTags, terr := o.store.GetTaskTags(old.ID)
		if terr != nil {
			return nil, terr
		}
		tagNames = make([]string, 0, len(oldTags))
		for _, tg := range oldTags {
			tagNames = append(tagNames, tg.Name)
		}
	}

	title := old.Title
	if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
		title = *patch.Title
	}
	notes := old.Notes
	if patch.Notes != nil {
		notes = *patch.Notes
	}
	projectID := old.ProjectID
	if patch.ClearProjectID {
		projectID = nil
	} else if patch.ProjectID != nil {
		projectID = patch.ProjectID
	}
	est := old.EstimatedMinutes
	if patch.EstimatedMinutes != nil {
		est = *patch.EstimatedMinutes
	}
	prio := old.PriorityScore
	if patch.PriorityScore != nil {
		prio = *patch.PriorityScore
	}
	urg := old.UrgencyScore
	if patch.UrgencyScore != nil {
		urg = *patch.UrgencyScore
	}
	energy := old.EnergyRequired
	if patch.EnergyRequired != nil {
		energy = *patch.EnergyRequired
	}
	ctxTag := old.ContextTag
	if patch.ContextTag != nil {
		ctxTag = *patch.ContextTag
		if !validContextTags[ctxTag] {
			ctxTag = "general"
		}
	}
	blockedBy := old.BlockedBy
	if patch.ClearBlockedBy {
		blockedBy = nil
	} else if patch.BlockedBy != nil {
		blockedBy = dedupeInt64(*patch.BlockedBy)
	}
	var nextUntil *string
	if until != nil {
		u := *until
		nextUntil = &u
	}

	return &storage.RecurrenceNext{
		Title:            title,
		Notes:            notes,
		ProjectID:        projectID,
		TagNames:         tagNames,
		EstimatedMinutes: est,
		PriorityScore:    prio,
		UrgencyScore:     urg,
		EnergyRequired:   energy,
		ContextTag:       ctxTag,
		BlockedBy:        blockedBy,
		RecurrenceRule:   ruleStr,
		RecurrenceCount:  count,
		RecurrenceUntil:  nextUntil,
		SeriesID:         seriesID,
		DueDate:          nextDue,
		ScheduledStart:   nextStart,
		ScheduledEnd:     nextEnd,
	}, nil
}

// dateAfterYMD 判断 (ay,am,ad) 是否严格晚于 (by,bm,bd) 表示的日历日。
func dateAfterYMD(ay int, am time.Month, ad int, by int, bm time.Month, bd int) bool {
	if ay != by {
		return ay > by
	}
	if am != bm {
		return am > bm
	}
	return ad > bd
}
