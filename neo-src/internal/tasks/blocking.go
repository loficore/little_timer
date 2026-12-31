package tasks

import "little-timer/internal/domain"

// validateBlockedBy 校验 blocked_by 列表（spec §6.2）：
//   - 每个 id 必须存在；
//   - taskID > 0 时不得包含自身（taskID == 0 表示新建任务，尚无 id）；
//   - 基于现有 blocked_by 边与本次新边检测是否成环。
//
// 重复 id 由调用方去重；全部非法情况统一返回 ErrBlockedByCycle（400）。
func (o *Operations) validateBlockedBy(taskID int64, ids []int64) error {
	deduped := dedupeInt64(ids)
	if len(deduped) == 0 {
		return nil
	}
	for _, bid := range deduped {
		if taskID > 0 && bid == taskID {
			return ErrBlockedByCycle
		}
	}
	statuses, err := o.store.GetTaskStatuses(deduped)
	if err != nil {
		return err
	}
	for _, bid := range deduped {
		if _, ok := statuses[bid]; !ok {
			return ErrBlockedByCycle
		}
	}
	edges, err := o.store.ListBlockedByEdges()
	if err != nil {
		return err
	}
	// 邻接表方向：依赖方 → 被依赖方（A 的 blocked_by 含 B 即 A → B）。
	// 若从任一新的 blocker 出发能到达 taskID，则加入这些边后成环。
	if taskID > 0 {
		adj := make(map[int64][]int64, len(edges)+1)
		for id, blockers := range edges {
			if id == taskID {
				continue // 本次更新会全量替换 taskID 的 blocked_by
			}
			adj[id] = blockers
		}
		adj[taskID] = deduped
		for _, bid := range deduped {
			if reaches(adj, bid, taskID) {
				return ErrBlockedByCycle
			}
		}
	}
	return nil
}

// reaches 在邻接表中判断从 start 出发是否存在到达 target 的有向路径。
func reaches(adj map[int64][]int64, start, target int64) bool {
	if start == target {
		return true
	}
	visited := map[int64]bool{start: true}
	stack := []int64{start}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, next := range adj[cur] {
			if next == target {
				return true
			}
			if !visited[next] {
				visited[next] = true
				stack = append(stack, next)
			}
		}
	}
	return false
}

// checkBlockers 返回 blockedBy 中仍未完成（status != done）的 blocker id 列表，
// 按传入顺序；不存在的 id 忽略（与列表 blocked 筛选的 INNER JOIN 语义一致）。
func (o *Operations) checkBlockers(taskID int64, blockedBy []int64) ([]int64, error) {
	if len(blockedBy) == 0 {
		return nil, nil
	}
	deduped := dedupeInt64(blockedBy)
	statuses, err := o.store.GetTaskStatuses(deduped)
	if err != nil {
		return nil, err
	}
	var unfinished []int64
	for _, bid := range deduped {
		st, ok := statuses[bid]
		if !ok {
			continue
		}
		if st != domain.TaskStatusDone {
			unfinished = append(unfinished, bid)
		}
	}
	return unfinished, nil
}

// effectiveBlockedBy 返回本次 PATCH 生效后的 blocked_by 列表。
func effectiveBlockedBy(old *domain.TaskRow, patch UpdatePatch) []int64 {
	if patch.ClearBlockedBy {
		return nil
	}
	if patch.BlockedBy != nil {
		return dedupeInt64(*patch.BlockedBy)
	}
	if old != nil {
		return old.BlockedBy
	}
	return nil
}
