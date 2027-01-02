#!/usr/bin/env python3
"""把测量脚本产出的 samples.csv 汇总成 metrics.json（schema v1）。

用法:
    memory_report.py --samples samples.csv --out metrics.json \
        --scenario smoke --environment display=xvfb --environment build=webview,embed_ui \
        [--process-breakdown]

CSV 列（采样脚本写入，每次采样每个进程一行）:
    ts,phase,process,pid,pss_kb,uss_kb,rss_kb,cpu_ticks,threads

口径（与计划的 §3.1 一致）:
- PSS 是主指标：按阶段取后 50% 样本、先对应用进程求和再取中位数；
- CPU 用 utime+stime 差分 / 墙钟 / CLK_TCK；
- 桌面合成器（mutter / Xvfb）单独记录，不计入应用合计；
- cold_idle 只保留在 phases 里，不参与 summary（首帧/冷启动噪声）；
- `--process-breakdown` 额外在 summary.by_process 里按进程给出 idle 阶段的
  PSS/CPU 中位数（同样只含应用进程，按 PSS 降序）。
"""

import argparse
import csv
import json
import os
import statistics
import sys

SCHEMA = 1
APP_PROCESSES = ("server-webview", "little-timer-ui", "WebKitWebProcess", "WebKitNetworkProcess")
COLUMNS = ("ts", "phase", "process", "pid", "pss_kb", "uss_kb", "rss_kb", "cpu_ticks", "threads")
INT_COLUMNS = ("ts", "pid", "pss_kb", "uss_kb", "rss_kb", "cpu_ticks", "threads")


def fail(message):
    print(f"memory_report: {message}", file=sys.stderr)
    sys.exit(2)


def load_rows(path):
    if not os.path.exists(path):
        fail(f"找不到 samples: {path}")
    with open(path, newline="") as f:
        reader = csv.DictReader(f)
        missing = [c for c in COLUMNS if c not in (reader.fieldnames or [])]
        if missing:
            fail(f"samples 缺少列: {', '.join(missing)}")
        rows = []
        for raw in reader:
            row = {"phase": raw["phase"], "process": raw["process"]}
            for col in INT_COLUMNS:
                try:
                    row[col] = int(raw[col])
                except (TypeError, ValueError):
                    fail(f"列 {col} 不是整数: {raw!r}")
            rows.append(row)
    if not rows:
        fail("samples 为空")
    return rows


def group_by_phase(rows):
    phases = {}
    for row in rows:
        phases.setdefault(row["phase"], []).append(row)
    for phase_rows in phases.values():
        phase_rows.sort(key=lambda r: r["ts"])
    return phases


def app_rows(rows):
    return [r for r in rows if r["process"] in APP_PROCESSES]


def tail_timestamps(rows):
    """阶段内用于统计的后 50% 时间戳（含中间点）。"""
    timestamps = sorted({r["ts"] for r in rows})
    tail_count = (len(timestamps) + 1) // 2
    return timestamps[-tail_count:]


def tail_medians(rows):
    """返回 (pss_kb, uss_kb, rss_kb) 的中位数：后 50% 时间戳，逐时间戳求和后取中位。"""
    keep = set(tail_timestamps(rows))
    by_ts = {}
    for row in rows:
        if row["ts"] in keep:
            bucket = by_ts.setdefault(row["ts"], [0, 0, 0])
            bucket[0] += row["pss_kb"]
            bucket[1] += row["uss_kb"]
            bucket[2] += row["rss_kb"]
    if not by_ts:
        fail("阶段内没有应用进程样本")
    pss = statistics.median(v[0] for v in by_ts.values())
    uss = statistics.median(v[1] for v in by_ts.values())
    rss = statistics.median(v[2] for v in by_ts.values())
    return pss, uss, rss


def cpu_pct(rows):
    """按时长取各 (process, pid) 的 cpu tick 差分之和 / 墙钟。"""
    timestamps = sorted({r["ts"] for r in rows})
    if len(timestamps) < 2:
        return 0.0
    wall = timestamps[-1] - timestamps[0]
    if wall <= 0:
        return 0.0
    first = {}
    last = {}
    for row in rows:
        key = (row["process"], row["pid"])
        first.setdefault(key, row["cpu_ticks"])
        last[key] = row["cpu_ticks"]
    delta = sum(last[k] - first[k] for k in first)
    return delta / os.sysconf("SC_CLK_TCK") / wall * 100


def pss_series_mb(rows):
    """阶段内逐时间戳的应用进程 PSS 之和（MB），用于 soak 斜率。"""
    by_ts = {}
    for row in rows:
        by_ts[row["ts"]] = by_ts.get(row["ts"], 0) + row["pss_kb"]
    return sorted(by_ts.items())


def slope_mb_per_min(rows):
    series = pss_series_mb(rows)
    if len(series) < 2:
        return 0.0
    xs = [(ts - series[0][0]) / 60.0 for ts, _ in series]
    ys = [kb / 1024.0 for _, kb in series]
    mean_x = sum(xs) / len(xs)
    mean_y = sum(ys) / len(ys)
    var = sum((x - mean_x) ** 2 for x in xs)
    if var == 0:
        return 0.0
    cov = sum((x - mean_x) * (y - mean_y) for x, y in zip(xs, ys))
    return cov / var


def breakdown_by_process(rows):
    """按进程聚合 PSS/CPU 中位数（与 summary 同一套口径），按 PSS 降序。

    传入的应是应用进程行（app_rows），且共用与 summary 相同的时间窗；样本稳定时
    各进程的 pss_mb 之和与同一阶段的应用合计一致，便于回答“Go 后端占多少、
    WebKit 占多少”。（两者都是中位数，进程 PSS 剧烈波动时和会略有出入。）
    """
    tail = tail_timestamps(rows)
    keep = set(tail)
    series = {}
    groups = {}
    for row in rows:
        groups.setdefault(row["process"], []).append(row)
        if row["ts"] in keep:
            bucket = series.setdefault(row["process"], {})
            bucket[row["ts"]] = bucket.get(row["ts"], 0) + row["pss_kb"]
    breakdown = {}
    for name, group in groups.items():
        if name not in series:
            continue  # 只出现在时间窗外的瞬时进程不进拆分，也不进合计
        pss = statistics.median(series[name].get(ts, 0) for ts in tail)
        breakdown[name] = {
            "pss_mb": round(pss / 1024, 1),
            "cpu_pct": round(cpu_pct(group), 1),
        }
    return dict(sorted(breakdown.items(), key=lambda item: (-item[1]["pss_mb"], item[0])))


def summarize_phase(rows):
    pss, uss, rss = tail_medians(app_rows(rows))
    timestamps = sorted({r["ts"] for r in rows})
    return {
        "name": rows[0]["phase"],
        "duration_s": timestamps[-1] - timestamps[0],
        "samples": len(timestamps),
        "summary": {
            "pss_mb": round(pss / 1024, 1),
            "uss_mb": round(uss / 1024, 1),
            "rss_mb": round(rss / 1024, 1),
            "cpu_pct": round(cpu_pct(app_rows(rows)), 1),
        },
    }


def build(rows, scenario, environment, time_to_ready_ms=None, with_process_breakdown=False):
    phases = group_by_phase(rows)
    for name, phase_rows in phases.items():
        if not app_rows(phase_rows):
            fail(f"阶段 {name} 没有应用进程样本（server-webview / little-timer-ui / WebKitWebProcess / WebKitNetworkProcess）")
    # floor 加载的是空白页，没有计时场景，只要求 idle。
    for required in ("idle",) if scenario == "floor" else ("idle", "timer"):
        if required not in phases:
            fail(f"缺少阶段: {required}")

    order = ["cold_idle", "idle", "timer", "nav", "paused"]
    phase_docs = [summarize_phase(phases[name]) for name in order if name in phases]
    for name in phases:
        if name not in order:
            phase_docs.append(summarize_phase(phases[name]))

    idle = phase_docs[[p["name"] for p in phase_docs].index("idle")]["summary"]
    if scenario == "floor":
        summary = {
            "idle_pss_mb": idle["pss_mb"],
            "idle_cpu_pct": idle["cpu_pct"],
        }
    else:
        timer = phase_docs[[p["name"] for p in phase_docs].index("timer")]["summary"]
        summary = {
            "idle_pss_mb": idle["pss_mb"],
            "idle_cpu_pct": idle["cpu_pct"],
            "timer_pss_mb": timer["pss_mb"],
            "timer_cpu_pct": timer["cpu_pct"],
            # 斜率只对 soak 有意义；smoke 的几十秒窗口算出来的斜率只是噪声。
            "soak_slope_mb_per_min": round(slope_mb_per_min(app_rows(phases["timer"])), 2)
            if scenario == "soak"
            else None,
        }

    if with_process_breakdown:
        # 以 idle 阶段为准：summary 的主指标就是 idle，拆分要和它对得上。
        summary["by_process"] = breakdown_by_process(app_rows(phases["idle"]))

    return {
        "schema": SCHEMA,
        "scenario": scenario,
        "environment": environment,
        "time_to_ready_ms": time_to_ready_ms,
        "phases": phase_docs,
        "summary": summary,
    }


def parse_environment(pairs):
    env = {}
    for pair in pairs or []:
        if "=" not in pair:
            fail(f"--environment 需要 KEY=VALUE: {pair}")
        key, value = pair.split("=", 1)
        env[key] = value
    return env


def main(argv=None):
    parser = argparse.ArgumentParser(description="samples.csv → metrics.json（schema v1）")
    parser.add_argument("--samples", required=True)
    parser.add_argument("--out", required=True)
    parser.add_argument("--scenario", default="smoke")
    parser.add_argument("--time-to-ready-ms", type=int, default=None)
    parser.add_argument(
        "--process-breakdown",
        action="store_true",
        help="在 summary.by_process 里给出 idle 阶段按进程的 PSS/CPU 拆分",
    )
    parser.add_argument("--environment", action="append", default=[])
    args = parser.parse_args(argv)

    metrics = build(
        load_rows(args.samples),
        args.scenario,
        parse_environment(args.environment),
        args.time_to_ready_ms,
        args.process_breakdown,
    )

    out_dir = os.path.dirname(os.path.abspath(args.out))
    os.makedirs(out_dir, exist_ok=True)
    with open(args.out, "w") as f:
        json.dump(metrics, f, ensure_ascii=False, indent=2)
        f.write("\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
