#!/usr/bin/env python3
"""Generates the machine-readable test/coverage reports for litellm-go.

Inputs:
  - go test -json output file (argv[1])           -> reports/test-results.json
  - docs/FEATURE_MATRIX.md                        -> reports/feature-coverage.json
  - reports/upstream-test-inventory.json          -> reports/unsupported-tests.json
  - scripts/ported_tests.json (upstream -> Go map) used in both

Run: go test ./... -json > /tmp/go-test.json && python3 scripts/gen_reports.py /tmp/go-test.json
"""
import json
import os
import re
import sys
from collections import defaultdict

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
REPORTS = os.path.join(ROOT, "reports")
os.makedirs(REPORTS, exist_ok=True)


def test_results(raw_path):
    tests = []
    counts = defaultdict(int)
    if os.path.exists(raw_path):
        with open(raw_path) as fh:
            for line in fh:
                try:
                    ev = json.loads(line)
                except json.JSONDecodeError:
                    continue
                if ev.get("Action") == "run" and ev.get("Test"):
                    counts["total"] += 1
                if ev.get("Action") in ("pass", "fail", "skip") and ev.get("Test"):
                    tests.append({
                        "package": ev["Package"],
                        "test": ev["Test"],
                        "status": {"pass": "PASSED", "fail": "FAILED", "skip": "SKIPPED"}[ev["Action"]],
                    })
                    counts[tests[-1]["status"]] += 1
    else:
        print("warning: no go test json provided")
    out = {
        "summary": dict(counts),
        "tests": tests,
    }
    with open(os.path.join(REPORTS, "test-results.json"), "w") as fh:
        json.dump(out, fh, indent=1)
    return counts


def feature_coverage():
    path = os.path.join(ROOT, "docs", "FEATURE_MATRIX.md")
    rows = []
    status_re = re.compile(r"\|\s*([A-Z_]+)\s*\|$")
    section = ""
    counts = defaultdict(int)
    with open(path) as fh:
        for line in fh:
            if line.startswith("## "):
                section = line.strip("# \n")
                continue
            if line.startswith("|") and "Upstream Implementation" not in line and not line.startswith("|--") and "---" not in line:
                cols = [c.strip() for c in line.strip().strip("|").split("|")]
                if len(cols) >= 6:
                    status = cols[5]
                    counts[status] += 1
                    rows.append({
                        "section": section,
                        "feature": cols[0],
                        "upstream_impl": cols[1],
                        "upstream_tests": cols[2],
                        "go_impl": cols[3],
                        "go_tests": cols[4],
                        "status": status,
                    })
    out = {
        "summary": dict(counts),
        "total_features": len(rows),
        "features": rows,
    }
    with open(os.path.join(REPORTS, "feature-coverage.json"), "w") as fh:
        json.dump(out, fh, indent=1)
    return dict(counts)


def unsupported_tests():
    inv_path = os.path.join(REPORTS, "upstream-test-inventory.json")
    ported_path = os.path.join(ROOT, "scripts", "ported_tests.json")
    if not os.path.exists(inv_path):
        print("warning: upstream inventory missing")
        return
    inv = json.load(open(inv_path))
    ported = json.load(open(ported_path)) if os.path.exists(ported_path) else {"ported": []}
    ported_files = {p["upstream_file"] for p in ported.get("ported", [])}

    unported = []
    for f in inv.get("files", []):
        if f["file"] not in ported_files:
            unported.append({
                "file": f["file"],
                "category": f["category"],
                "test_count": f["test_count"],
                "status": "NOT_PORTED",
            })
    out = {
        "upstream_total_test_files": inv.get("total_test_files"),
        "upstream_total_test_functions": inv.get("total_test_functions"),
        "ported_count": len(ported.get("ported", [])),
        "not_ported_count": len(unported),
        "not_ported_reason": "Upstream suite is 63,283 test functions across 4,949 files; "
                             "the Go port covers the implemented core contract (see docs/TESTING_STRATEGY.md "
                             "porting map and docs/FEATURE_MATRIX.md). Unported tests are classified, not hidden.",
        "not_ported_files": unported,
    }
    with open(os.path.join(REPORTS, "unsupported-tests.json"), "w") as fh:
        json.dump(out, fh, indent=1)
    print(f"unsupported-tests.json: {len(unported)} files marked NOT_PORTED, {len(ported.get('ported', []))} ported")


if __name__ == "__main__":
    counts = test_results(sys.argv[1] if len(sys.argv) > 1 else "")
    fc = feature_coverage()
    unsupported_tests()
    print("test summary:", dict(counts))
    print("feature coverage:", fc)
