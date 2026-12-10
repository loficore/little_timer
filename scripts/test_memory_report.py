"""memory_report.py 的单元测试：固定 CSV → metrics.json 汇总口径。"""

import csv
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.path.join(HERE, "memory_report.py")
CLK_TCK = os.sysconf("SC_CLK_TCK")
HEADER = ["ts", "phase", "process", "pid", "pss_kb", "uss_kb", "rss_kb", "cpu_ticks", "threads"]


def write_csv(path, rows):
    with open(path, "w", newline="") as f:
        w = csv.writer(f)
        w.writerow(HEADER)
        w.writerows(rows)


def run(samples, out, *extra):
    cmd = [sys.executable, SCRIPT, "--samples", samples, "--out", out, *extra]
    return subprocess.run(cmd, capture_output=True, text=True)


def idle_rows():
    """idle：两进程 PSS 递增，cpu 只涨在 server-webview 上；再塞一条合成器行验证被排除。"""
    rows = []
    for i, (ts, pss_srv, pss_wk, cpu_srv) in enumerate(
        [
            (100, 100000, 200000, 1000),
            (102, 110000, 210000, 1066),
            (104, 120000, 220000, 1133),
            (106, 130000, 230000, 1200),
        ]
    ):
        rows.append([ts, "idle", "server-webview", 11, pss_srv, pss_srv // 2, pss_srv * 2, cpu_srv, 40 + i])
        rows.append([ts, "idle", "WebKitWebProcess", 22, pss_wk, pss_wk // 2, pss_wk * 2, 500, 30 + i])
        rows.append([ts, "idle", "mutter", 33, 900000, 100000, 1000000, 700, 20])
    return rows


def timer_rows():
    rows = []
    for ts, pss_srv, pss_wk, cpu_srv, cpu_wk in [
        (200, 130000, 230000, 1200, 500),
        (202, 140000, 240000, 1300, 550),
        (204, 150000, 250000, 1400, 600),
    ]:
        rows.append([ts, "timer", "server-webview", 11, pss_srv, pss_srv // 2, pss_srv * 2, cpu_srv, 41])
        rows.append([ts, "timer", "WebKitWebProcess", 22, pss_wk, pss_wk // 2, pss_wk * 2, cpu_wk, 31])
    return rows


class MemoryReportTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.samples = os.path.join(self.tmp, "samples.csv")
        self.out = os.path.join(self.tmp, "metrics.json")

    def test_summary_pss_and_cpu(self):
        write_csv(self.samples, idle_rows() + timer_rows())
        res = run(
            self.samples,
            self.out,
            "--scenario",
            "smoke",
            "--environment",
            "display=xvfb",
            "--environment",
            "build=webview,embed_ui",
        )
        self.assertEqual(res.returncode, 0, res.stderr)
        with open(self.out) as f:
            metrics = json.load(f)

        # idle 后 50% 样本（ts 104/106）的 PSS 之和中位数：(340000+360000)/2 = 350000 kB
        self.assertAlmostEqual(metrics["summary"]["idle_pss_mb"], round(350000 / 1024, 1), places=1)
        # timer 后 50%（ts 202/204）：(380000+400000)/2 = 390000 kB
        self.assertAlmostEqual(metrics["summary"]["timer_pss_mb"], round(390000 / 1024, 1), places=1)

        # idle cpu：server 200 tick / 6 s / CLK_TCK = 33.3%（合成器行必须被排除）
        idle_cpu = 200 / CLK_TCK / 6 * 100
        self.assertAlmostEqual(metrics["summary"]["idle_cpu_pct"], round(idle_cpu, 1), places=1)
        # timer cpu：server 200 + webkit 100 tick / 4 s
        timer_cpu = 300 / CLK_TCK / 4 * 100
        self.assertAlmostEqual(metrics["summary"]["timer_cpu_pct"], round(timer_cpu, 1), places=1)

        self.assertIsNone(metrics["summary"]["soak_slope_mb_per_min"])

        phases = {p["name"]: p for p in metrics["phases"]}
        self.assertEqual(phases["idle"]["samples"], 4)
        self.assertAlmostEqual(phases["idle"]["duration_s"], 6)

    def test_soak_slope_only_for_soak(self):
        write_csv(self.samples, idle_rows() + timer_rows())
        res = run(self.samples, self.out, "--scenario", "soak")
        self.assertEqual(res.returncode, 0, res.stderr)
        with open(self.out) as f:
            metrics = json.load(f)
        # timer 阶段 PSS: 360000 → 400000 kB，跨 4 s；线性斜率换算成 MB/min
        xs = [0.0, 2 / 60, 4 / 60]
        ys = [360000 / 1024, 380000 / 1024, 400000 / 1024]
        mx = sum(xs) / 3
        my = sum(ys) / 3
        slope = sum((x - mx) * (y - my) for x, y in zip(xs, ys)) / sum((x - mx) ** 2 for x in xs)
        self.assertAlmostEqual(metrics["summary"]["soak_slope_mb_per_min"], round(slope, 2), places=2)

    def test_environment_echoed_verbatim(self):
        write_csv(self.samples, idle_rows() + timer_rows())
        res = run(self.samples, self.out, "--scenario", "smoke", "--environment", "runner=github-ubuntu-24.04")
        self.assertEqual(res.returncode, 0, res.stderr)
        with open(self.out) as f:
            metrics = json.load(f)
        self.assertEqual(metrics["schema"], 1)
        self.assertEqual(metrics["scenario"], "smoke")
        self.assertEqual(metrics["environment"]["runner"], "github-ubuntu-24.04")

    def test_cold_idle_excluded_from_summary(self):
        rows = idle_rows() + timer_rows()
        rows += [
            [50, "cold_idle", "server-webview", 11, 999999, 1, 1, 0, 10],
            [50, "cold_idle", "WebKitWebProcess", 22, 999999, 1, 1, 0, 10],
        ]
        write_csv(self.samples, rows)
        res = run(self.samples, self.out)
        self.assertEqual(res.returncode, 0, res.stderr)
        with open(self.out) as f:
            metrics = json.load(f)
        # cold_idle 只是记录在 phases 里，不参与 summary
        self.assertAlmostEqual(metrics["summary"]["idle_pss_mb"], round(350000 / 1024, 1), places=1)

    def test_missing_phase_fails(self):
        write_csv(self.samples, idle_rows())
        res = run(self.samples, self.out)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("timer", res.stderr.lower())

    def test_missing_samples_fails(self):
        res = run(os.path.join(self.tmp, "nope.csv"), self.out)
        self.assertNotEqual(res.returncode, 0)

    def test_floor_scenario_only_requires_idle(self):
        write_csv(self.samples, idle_rows())  # 没有 timer 样本
        res = run(self.samples, self.out, "--scenario", "floor", "--time-to-ready-ms", "1870")
        self.assertEqual(res.returncode, 0, res.stderr)
        with open(self.out) as f:
            metrics = json.load(f)
        self.assertEqual(metrics["scenario"], "floor")
        self.assertEqual(metrics["time_to_ready_ms"], 1870)
        self.assertNotIn("timer_cpu_pct", metrics["summary"])

    def test_report_splits_by_process(self):
        write_csv(self.samples, idle_rows() + timer_rows())
        res = run(self.samples, self.out, "--process-breakdown")
        self.assertEqual(res.returncode, 0, res.stderr)
        with open(self.out) as f:
            metrics = json.load(f)
        by = metrics["summary"]["by_process"]
        self.assertIn("server-webview", by)
        self.assertIn("pss_mb", by["server-webview"])
        self.assertIn("WebKitWebProcess", by)
        # 合成器不进应用拆分
        self.assertNotIn("mutter", by)
        # idle 后 50%（ts 104/106）按进程取 PSS 中位数再转 MB
        self.assertAlmostEqual(by["server-webview"]["pss_mb"], round(125000 / 1024, 1), places=1)
        self.assertAlmostEqual(by["WebKitWebProcess"]["pss_mb"], round(225000 / 1024, 1), places=1)
        # 按 PSS 降序
        self.assertEqual(list(by)[0], "WebKitWebProcess")
        # CPU 也按进程拆：WebKit 在 idle 不涨 tick，server-webview 涨 200 tick / 6 s
        self.assertEqual(by["WebKitWebProcess"]["cpu_pct"], 0.0)
        self.assertAlmostEqual(
            by["server-webview"]["cpu_pct"], round(200 / CLK_TCK / 6 * 100, 1), places=1
        )
        # 各进程之和 = 同一阶段的应用合计
        self.assertAlmostEqual(
            sum(v["pss_mb"] for v in by.values()),
            metrics["summary"]["idle_pss_mb"],
            places=1,
        )

    def test_process_breakdown_opt_in(self):
        write_csv(self.samples, idle_rows() + timer_rows())
        res = run(self.samples, self.out)
        self.assertEqual(res.returncode, 0, res.stderr)
        with open(self.out) as f:
            metrics = json.load(f)
        self.assertNotIn("by_process", metrics["summary"])

    def test_smoke_carries_time_to_ready(self):
        write_csv(self.samples, idle_rows() + timer_rows())
        res = run(self.samples, self.out, "--scenario", "smoke", "--time-to-ready-ms", "2100")
        self.assertEqual(res.returncode, 0, res.stderr)
        with open(self.out) as f:
            metrics = json.load(f)
        self.assertEqual(metrics["time_to_ready_ms"], 2100)


if __name__ == "__main__":
    unittest.main()
