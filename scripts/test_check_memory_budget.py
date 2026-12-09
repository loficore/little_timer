"""check-memory-budget.py 的单元测试：相对回归、绝对上限、环境不可比。"""

import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.path.join(HERE, "check-memory-budget.py")

ENV = {"runner": "github-ubuntu-24.04", "display": "xvfb", "build": "webview,embed_ui"}
SUMMARY = {
    "idle_pss_mb": 320.0,
    "idle_cpu_pct": 1.0,
    "timer_pss_mb": 380.0,
    "timer_cpu_pct": 12.0,
    "soak_slope_mb_per_min": 0.2,
}


def write_json(path, payload):
    with open(path, "w") as f:
        json.dump(payload, f)


def read_json(path):
    with open(path) as f:
        return json.load(f)


class BudgetCheckTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.metrics = os.path.join(self.tmp, "metrics.json")
        self.baseline = os.path.join(self.tmp, "baseline.json")
        self.budget = os.path.join(self.tmp, "budget.json")
        write_json(self.budget, {"schema": 1, "max_regression_pct": 15, "ceilings": {"timer_cpu_pct": 40}})
        write_json(
            self.baseline,
            {"schema": 1, "scenario": "smoke", "environment": ENV, "summary": SUMMARY},
        )

    def run_check(self, current, *extra):
        write_json(self.metrics, current)
        cmd = [sys.executable, SCRIPT, self.metrics, self.baseline, "--budget", self.budget, *extra]
        return subprocess.run(cmd, capture_output=True, text=True)

    def metrics_with(self, factor=None, **overrides):
        summary = dict(SUMMARY)
        if factor is not None:
            summary = {k: round(v * factor, 2) for k, v in summary.items()}
        summary.update(overrides)
        return {"schema": 1, "scenario": "smoke", "environment": dict(ENV), "summary": summary}

    def test_within_threshold_passes(self):
        res = self.run_check(self.metrics_with(1.05))
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn("PASS", res.stdout)

    def test_regression_fails(self):
        res = self.run_check(self.metrics_with(None, timer_pss_mb=456.0))
        self.assertEqual(res.returncode, 1, res.stderr)
        self.assertIn("FAIL", res.stdout)

    def test_advisory_regression_exits_zero(self):
        res = self.run_check(self.metrics_with(None, timer_pss_mb=456.0), "--advisory")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn("WARN", res.stdout)

    def test_ceiling_breach_fails(self):
        res = self.run_check(self.metrics_with(None, timer_cpu_pct=50.0))
        self.assertEqual(res.returncode, 1, res.stderr)
        self.assertIn("timer_cpu_pct", res.stdout)

    def test_environment_mismatch_is_incomparable(self):
        current = self.metrics_with(1.0)
        current["environment"]["display"] = "mutter"
        res = self.run_check(current)
        self.assertEqual(res.returncode, 2)
        self.assertIn("不可比", res.stdout + res.stderr)

    def test_carrier_mismatch_is_incomparable(self):
        baseline = read_json(self.baseline)
        baseline["environment"]["carrier"] = "data"
        write_json(self.baseline, baseline)
        current = self.metrics_with(1.0)
        current["environment"]["carrier"] = "http"
        res = self.run_check(current)
        self.assertEqual(res.returncode, 2)
        self.assertIn("carrier", res.stdout + res.stderr)

    def test_same_carrier_and_wallpaper_pass(self):
        baseline = read_json(self.baseline)
        baseline["environment"]["carrier"] = "http"
        baseline["environment"]["wallpaper"] = "none"
        write_json(self.baseline, baseline)
        current = self.metrics_with(1.0)
        current["environment"]["carrier"] = "http"
        current["environment"]["wallpaper"] = "none"
        res = self.run_check(current)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("PASS", res.stdout)

    def test_wallpaper_mismatch_is_incomparable(self):
        baseline = read_json(self.baseline)
        baseline["environment"]["wallpaper"] = "none"
        write_json(self.baseline, baseline)
        current = self.metrics_with(1.0)
        current["environment"]["wallpaper"] = "wall.jpg"
        res = self.run_check(current)
        self.assertEqual(res.returncode, 2)
        self.assertIn("wallpaper", res.stdout + res.stderr)

    def test_old_baseline_without_carrier_still_compares(self):
        # 旧 baseline 没有 carrier/wallpaper 字段时按「缺失即跳过」处理，保持兼容。
        current = self.metrics_with(1.0)
        current["environment"]["carrier"] = "http"
        current["environment"]["wallpaper"] = "none"
        res = self.run_check(current)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)

    def test_missing_environment_field_is_incomparable(self):
        current = self.metrics_with(1.0)
        del current["environment"]["build"]
        res = self.run_check(current)
        self.assertEqual(res.returncode, 2)
        self.assertIn("不可比", res.stdout + res.stderr)

    def test_scenario_mismatch_is_incomparable(self):
        current = self.metrics_with(1.0)
        current["scenario"] = "soak"
        res = self.run_check(current)
        self.assertEqual(res.returncode, 2)
        self.assertIn("不可比", res.stdout + res.stderr)

    def test_missing_summary_fails(self):
        current = self.metrics_with(1.0)
        del current["summary"]
        res = self.run_check(current)
        self.assertEqual(res.returncode, 2)


if __name__ == "__main__":
    unittest.main()
