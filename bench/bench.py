#!/usr/bin/env python3
"""Benchmark everystate-go against everystate: wall time, states/s and peak RSS.

usage: bench/bench.py [--ours bin/everystate] [--oracle PATH] [--workers 1,8,32] [--reps 3]
"""
import argparse, json, os, resource, subprocess, time

CASES = [  # (name, dir, spec, cfg)
    ('workers-ok', 'testdata/upstream/workers/ok', 'Base.tla', 'Base.cfg'),
    ('constraints-ok', 'testdata/upstream/workers/constraints-ok', 'Base.tla', 'Base.cfg'),
    ('many-init', 'testdata/upstream/workers/many-init', 'Base.tla', 'Base.cfg'),
    ('DocQueue-Stuck', 'testdata/local/DocQueue-Stuck', 'DocQueue.tla', 'DocQueue.cfg'),
    ('big-N90', 'bench/specs/big', 'Base.tla', 'Base.cfg'),
    ('issue15', 'testdata/upstream/regress/issue15-exists-over-filtered-function-set', 'Issue15.tla', 'Issue15.cfg'),
]

def run(binary, d, spec, cfg, w):
    pid = os.fork()
    if pid == 0:
        os.chdir(d)
        fd = os.open(os.devnull, os.O_WRONLY)
        os.dup2(fd, 1); os.dup2(fd, 2)
        os.execv(binary, [binary, '-json', '-workers', str(w), '-config', cfg, spec])
    t = time.perf_counter()
    _, status, ru = os.wait4(pid, 0)
    return time.perf_counter() - t, ru.ru_maxrss // 1024

def distinct(binary, d, spec, cfg):
    out = subprocess.run([binary, '-json', '-config', cfg, spec], cwd=d, capture_output=True, text=True).stdout
    return json.loads(out.strip().splitlines()[-1])['distinct']

ap = argparse.ArgumentParser()
ap.add_argument('--ours', default='bin/everystate')
ap.add_argument('--oracle', default='/tmp/research-everystate/target/release/everystate')
ap.add_argument('--workers', default='1,8,32')
ap.add_argument('--reps', type=int, default=3)
a = ap.parse_args()
ours, oracle = os.path.abspath(a.ours), os.path.abspath(a.oracle)
print(f"{'case':16} {'distinct':>9} {'w':>3} | {'go s':>7} {'go ds/s':>9} {'go MB':>6} | {'es s':>7} {'es ds/s':>9} {'es MB':>6}")
for name, d, spec, cfg in CASES:
    n = distinct(ours, d, spec, cfg)
    for w in [int(x) for x in a.workers.split(',')]:
        row = []
        for b in (ours, oracle):
            best = min((run(b, d, spec, cfg, w) for _ in range(a.reps)), key=lambda r: r[0])
            row.append(best)
        (gt, gm), (et, em) = row
        print(f"{name:16} {n:9} {w:3} | {gt:7.3f} {n/gt:9.0f} {gm:6} | {et:7.3f} {n/et:9.0f} {em:6}")
