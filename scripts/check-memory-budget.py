#!/usr/bin/env python3
"""对比 metrics.json 与基线：相对回归 + 绝对上限，环境不可比时拒绝比较。

用法:
    check-memory-budget.py METRICS BASELINE [--max-regression 0.15] [--advisory] [--budget FILE]

退出码:
    0  通过（--advisory 时超限也只 WARN）
    1  超过相对阈值或绝对上限
    2  输入缺失 / 环境不可比（display、build、webkit、runner、carrier、wallpaper 任一不匹配）

阈值来源优先级：--max-regression > baseline.max_regression_pct > budget.max_regression_pct > 15。
CEILINGS 由 baseline.ceilings 覆盖 budget.ceilings；budget 默认取 baseline 同目录的
memory-budget-ci.json（存在时）。
"""

import argparse
import json
import os
import sys

# carrier（floor 页载体 data|http）与 wallpaper（文件名|none）也参与可比性判断：
# 不同载体的 floor 数字不可比。旧 baseline 没有这两个字段时按「缺失即跳过」处理。
ENV_KEYS = ("runner", "display", "build", "webkit", "carrier", "wallpaper")


def die(message):
    print(f"不可比或输入无效: {message}", file=sys.stderr)
    sys.exit(2)


def load(path, what):
    try:
        with open(path) as f:
            return json.load(f)
    except FileNotFoundError:
        die(f"找不到 {what}: {path}")
    except (OSError, json.JSONDecodeError) as e:
        die(f"读不了 {what} {path}: {e}")


def check_environment(current, baseline):
    base_env = baseline.get("environment")
    cur_env = current.get("environment")
    if not isinstance(base_env, dict) or not base_env:
        die("baseline 缺少 environment")
    if not isinstance(cur_env, dict):
        die("metrics 缺少 environment")
    problems = []
    for key in ENV_KEYS:
        if key not in base_env:
            continue
        if key not in cur_env:
            problems.append(f"{key} 缺失")
        elif str(cur_env[key]) != str(base_env[key]):
            problems.append(f"{key}: baseline={base_env[key]} current={cur_env[key]}")
    if problems:
        die("环境不匹配（" + "; ".join(problems) + "）")


def resolve_threshold(args, baseline, budget):
    if args.max_regression is not None:
        return args.max_regression
    for source in (baseline, budget):
        value = source.get("max_regression_pct")
        if value is not None:
            return float(value) / 100.0
    return 0.15


def resolve_ceilings(baseline, budget):
    ceilings = dict(budget.get("ceilings") or {})
    ceilings.update(baseline.get("ceilings") or {})
    return ceilings


def main(argv=None):
    parser = argparse.ArgumentParser(description="metrics.json 相对基线回归检查")
    parser.add_argument("metrics")
    parser.add_argument("baseline")
    parser.add_argument("--max-regression", type=float, default=None, help="允许的相对涨幅，如 0.15")
    parser.add_argument("--advisory", action="store_true", help="超限只 WARN，仍 exit 0")
    parser.add_argument("--budget", default=None, help="阈值文件，默认 baseline 同目录 memory-budget-ci.json")
    args = parser.parse_args(argv)

    current = load(args.metrics, "metrics")
    baseline = load(args.baseline, "baseline")

    budget_path = args.budget
    if budget_path is None:
        candidate = os.path.join(os.path.dirname(os.path.abspath(args.baseline)), "memory-budget-ci.json")
        budget_path = candidate if os.path.exists(candidate) else None
    budget = load(budget_path, "budget") if budget_path else {}

    if not isinstance(current.get("summary"), dict) or not isinstance(baseline.get("summary"), dict):
        die("metrics/baseline 缺少 summary")
    check_environment(current, baseline)
    if baseline.get("scenario") and current.get("scenario") != baseline.get("scenario"):
        die(f"场景不可比: baseline={baseline.get('scenario')} current={current.get('scenario')}")

    threshold = resolve_threshold(args, baseline, budget)
    ceilings = resolve_ceilings(baseline, budget)

    rows = []
    failed = False
    base_summary = baseline["summary"]
    cur_summary = current["summary"]
    for metric, base_value in base_summary.items():
        if not isinstance(base_value, (int, float)):
            continue
        cur_value = cur_summary.get(metric)
        if cur_value is None:
            rows.append((metric, base_value, None, "MISSING"))
            failed = True
            continue
        delta_pct = (cur_value - base_value) / abs(base_value) * 100 if base_value else 0.0
        status = "PASS"
        if base_value and cur_value > base_value * (1 + threshold):
            status = "FAIL"
            failed = True
        ceiling = ceilings.get(metric)
        if ceiling is not None and cur_value > float(ceiling):
            status = "CEIL"
            failed = True
        rows.append((metric, base_value, cur_value, f"{delta_pct:+.1f}% {status}"))

    print(f"environment: {json.dumps(current.get('environment'), ensure_ascii=False, sort_keys=True)}")
    print(f"max_regression: {threshold * 100:.0f}%  ceilings: {json.dumps(ceilings, sort_keys=True)}")
    print(f"{'metric':<26}{'baseline':>12}{'current':>12}{'delta':>16}")
    for metric, base_value, cur_value, status in rows:
        cur_text = "missing" if cur_value is None else f"{cur_value:g}"
        print(f"{metric:<26}{base_value:>12g}{cur_text:>12}{status:>16}")

    if failed:
        if args.advisory:
            print("WARN: 超限但 --advisory，退出码保持 0")
            return 0
        print("FAIL: 超限")
        return 1
    print("PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
