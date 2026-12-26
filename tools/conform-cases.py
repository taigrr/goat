#!/usr/bin/env python3
"""Writes the trace-conformance compat cases (testdata/conform/<case>/) from everystate's
conform tests (MIT): specs, configurations and traces, run as `conform -trace t.jsonl`."""
import json, os, shutil, sys

src = sys.argv[1] if len(sys.argv) > 1 else 'everystate/src'
out = sys.argv[2] if len(sys.argv) > 2 else os.path.join(os.path.dirname(__file__), '../testdata/conform')
shutil.rmtree(out, ignore_errors=True)

TWO = r"""---- MODULE Two ----
EXTENDS Naturals
VARIABLES x, y
Init == x = 0 /\ y = 0
IncX == x < 3 /\ x' = x + 1 /\ y' = y
IncY == y < 3 /\ y' = y + 1 /\ x' = x
Next == IncX \/ IncY
Bound == x < 2
YSmall == y < 2
SumSmall == x + y < 3
===="""
PROCS = r"""---- MODULE Procs ----
CONSTANT Procs
VARIABLE pc
Init == pc = [p \in Procs |-> "idle"]
Start(p) == pc[p] = "idle" /\ pc' = [pc EXCEPT ![p] = "busy"]
Stop(p) == pc[p] = "busy" /\ pc' = [pc EXCEPT ![p] = "idle"]
Next == \E p \in Procs : Start(p) \/ Stop(p)
===="""
TYPES = r"""---- MODULE Types ----
EXTENDS Naturals, Sequences
CONSTANTS a, b
VARIABLES n, flag, str, mv, seq, set, rec, fn, ifn, nested, recs, empty, none
vars == <<n, flag, str, mv, seq, set, rec, fn, ifn, nested, recs, empty, none>>
Init == /\ n = 1 /\ flag = TRUE /\ str = "hi" /\ mv = a
        /\ seq = <<1, 2, 3>> /\ set = {3, 1, 2}
        /\ rec = [x |-> 1, y |-> "s"]
        /\ fn = [p \in {a, b} |-> IF p = a THEN 0 ELSE 1]
        /\ ifn = [i \in {3, 5} |-> i * 2]
        /\ nested = [q |-> <<{a}, {}>>, m |-> [p \in {a, b} |-> {<<1, "x">>}]]
        /\ recs = {[k |-> 1, j |-> 1], [k |-> 1, j |-> 2]}
        /\ empty = <<>> /\ none = {}
Next == UNCHANGED vars
===="""
n = 0
def case(name, mod, text, cfg, trace, args=(), extra=None):
    global n
    d = os.path.join(out, name)
    os.makedirs(d, exist_ok=True)
    open(os.path.join(d, mod + '.tla'), 'w').write(text + '\n')
    open(os.path.join(d, mod + '.cfg'), 'w').write(cfg + '\n')
    if not isinstance(trace, str):
        trace = '\n'.join(json.dumps(o) for o in trace) + '\n'
    open(os.path.join(d, 't.jsonl'), 'w').write(trace)
    for k, v in (extra or {}).items():
        open(os.path.join(d, k), 'w').write(v)
    json.dump({'spec': mod + '.tla', 'cfg': mod + '.cfg', 'args': ['conform', '-trace', 't.jsonl', *args]}, open(os.path.join(d, 'case.json'), 'w'))
    n += 1

C2 = 'INIT Init\nNEXT Next'
two = lambda name, trace, args=(), cfg=C2: case(name, 'Two', TWO, cfg, trace, args)
two('partial', [{'state': {'x': 0}}, {'state': {'x': 1}}, {'state': {'x': 1}}, {'state': {'x': 2}}], ['-behavior'])
two('empty-obs', [{'state': {}}, {'state': {}}, {'state': {}}])
two('actions-only', [{'state': {'x': 0, 'y': 0}}, {'action': 'IncY'}, {'action': 'IncY'}, {'action': 'IncY'}, {'action': 'IncX', 'state': {'y': 3}}])
two('actions-too-many', [{'state': {'x': 0, 'y': 0}}, {'action': 'IncY'}, {'action': 'IncY'}, {'action': 'IncY'}, {'action': 'IncY'}])
two('first-is-step', [{'action': 'IncX', 'state': {'x': 1}}, {'action': 'IncX'}], ['-behavior'])
two('first-is-step-bad', [{'action': 'IncX', 'state': {'x': 2}}])
H = [{'state': {'x': 0, 'y': 0}}, {'action': 'IncX', 'state': {'x': 1, 'y': 2}}]
two('hidden-strict', H)
two('hidden-1', H, ['-hidden', '1'])
two('hidden-2', H, ['-hidden', '2', '-behavior'])
two('hidden-3-any', [{'state': {'x': 0, 'y': 0}}, {'state': {'x': 1, 'y': 0}}], ['-hidden', '3'])
two('hidden-init', [{'state': {'x': 1, 'y': 1}}])
two('hidden-init-2', [{'state': {'x': 1, 'y': 1}}], ['-hidden', '2'])
two('hidden-init-1', [{'state': {'x': 1, 'y': 1}}], ['-hidden', '1'])
two('hidden-after', [{'state': {'x': 0, 'y': 0}}, {'action': 'IncX', 'state': {'x': 1, 'y': 1}}], ['-hidden', '1'])
two('hidden-impossible', [{'state': {'x': 0, 'y': 0}}, {'action': 'IncX', 'state': {'x': 0, 'y': 2}}], ['-hidden', '3'])
S = [{'state': {'x': 0, 'y': 0}}, {'state': {'x': 0, 'y': 0}}, {'action': 'IncX', 'state': {'x': 1}}]
two('stutter-strict', S)
two('stutter', S, ['-stutter', '-behavior'])
two('stutter-action', [{'state': {'x': 0, 'y': 0}}, {'action': 'IncX', 'state': {'x': 0, 'y': 0}}], ['-stutter'])
two('stutter-gap', [{'state': {'x': 0, 'y': 0}}, {'state': {'x': 0, 'y': 0}}, {'state': {'x': 2, 'y': 0}}], ['-stutter'])
two('limit', [{'state': {}}, {'state': {}}, {'state': {}}], ['-limit', '2'])
two('limit-ok', [{'state': {}}, {'state': {}}, {'state': {}}], ['-limit', '3'])
CT = [{'state': {'x': 0}}, {'state': {'x': 1}}, {'state': {'x': 2}}]
two('constraint', CT, cfg='INIT Init\nNEXT Next\nCONSTRAINT Bound')
two('noconstraints', CT, ['-noconstraints'], cfg='INIT Init\nNEXT Next\nCONSTRAINT Bound')
FULL = [{'state': {'x': 0, 'y': 0}}, {'state': {'x': 1, 'y': 0}}, {'state': {'x': 1, 'y': 1}}, {'state': {'x': 1, 'y': 2}}, {'state': {'x': 2, 'y': 2}}]
two('invariant', FULL, ['-behavior'], cfg='INIT Init\nNEXT Next\nINVARIANT YSmall')
two('invariant-blind', [{'state': {}}] * 4, cfg='INIT Init\nNEXT Next\nINVARIANT SumSmall')
two('invariant-some', [{'state': {}}] * 3, cfg='INIT Init\nNEXT Next\nINVARIANT YSmall')
two('format-lines', '{"state":{"x":0}}\n\n{"ts":1,"level":"info","msg":"boot"}\r\n{"ts":2,"action":"IncX","state":{"x":1},"note":[1,{"a":null}]}\n')
two('format-array', '[\n  {"state": {"x": 0}},\n  {"action": "IncX"},\n  {"action": "IncX", "state": {"x": 3}}\n]\n')
two('format-empty-array', '[]')
two('format-bom', '\ufeff{"state":{"x":0}}')
two('format-float', '{"state":{"x":0}}\n{"action":"IncX","state":{"x":1e0}}')
two('format-unicode', '{"state":{"x":0,"y":"\\u0041"}}')
for i, t in enumerate(['{"state":{"x":0}}\n{"state":{"x":1}\n', '{"state":{"x":0}}\nnot json', '{"state":{"x":0}} {"state":{"x":1}}',
                       '{"state":{"x":0}}\n{"state":{"z":1}}', '{"action":"IncZ"}', '{"action":"IncX","params":[1]}', '{"state":[1]}',
                       '{"action":7}', '[1]', '{"state":{"x":0,"x":0}}', '{"level":"info"}', '']):
    two(f'trace-error-{i}', t)
P = 'INIT Init\nNEXT Next\nCONSTANT Procs = {p1, p2}'
procs = lambda name, trace, args=(): case(name, 'Procs', PROCS, P, trace, args)
procs('params-ok', [{'action': 'Start', 'params': ['p1']}, {'action': 'Stop', 'params': {'p': 'p1'}, 'state': {'pc': {'p1': 'idle', 'p2': 'idle'}}}])
procs('params-partial', [{'action': 'Start', 'params': ['p2'], 'state': {'pc': {'p2': 'busy', '...': 0}}}])
procs('params-wrong', [{'action': 'Start', 'params': ['p1']}, {'action': 'Stop', 'params': ['p2']}])
procs('params-any', [{'action': 'Start'}, {'action': 'Start'}])
procs('params-any-1', [{'action': 'Start'}])
procs('params-none', [{'action': 'Start'}, {'action': 'Start'}, {'action': 'Start'}])
procs('params-too-many', [{'action': 'Start', 'params': ['p1', 'p2']}])
procs('params-bad-name', [{'action': 'Start', 'params': {'q': 'p1'}}])
TC = 'INIT Init\nNEXT Next\nCONSTANTS a = a\n b = b'
yes = [{'n': 1, 'flag': True, 'str': 'hi'}, {'n': 1.0}, {'mv': 'a'}, {'seq': [1, 2, 3]}, {'seq': {'1': 1, '2': 2, '3': 3}},
       {'seq': {'2': 2, '...': True}}, {'set': [1, 2, 3]}, {'set': [2, 3, 1]}, {'rec': {'x': 1, 'y': 's'}}, {'rec': {'y': 's', 'x': 1}},
       {'rec': {'x': 1, '...': 0}}, {'rec': {'...': 0}}, {'fn': {'a': 0, 'b': 1}}, {'fn': {'b': 1, '...': 0}}, {'ifn': {'3': 6, '5': 10}},
       {'nested': {'q': [['a'], []], 'm': {'a': [[1, 'x']], 'b': [[1, 'x']]}}}, {'nested': {'m': {'a': [[1, 'x']], '...': 0}, '...': 0}},
       {'recs': [{'k': 1, 'j': 2}, {'k': 1, 'j': 1}]}, {'recs': [{'k': 1, '...': 0}, {'k': 1, 'j': 1}]}, {'empty': []}, {'empty': {}}, {'none': []}, {}]
no = [{'n': 2}, {'n': '1'}, {'n': 1.5}, {'n': True}, {'n': None}, {'flag': 'TRUE'}, {'flag': 1}, {'str': 'Hi'}, {'mv': 'b'},
      {'seq': [3, 2, 1]}, {'seq': [1, 2]}, {'set': [1, 2]}, {'set': [1, 2, 3, 3]}, {'rec': {'x': 1}}, {'rec': {'x': 1, 'y': 's', 'z': 0}},
      {'fn': {'a': 0}}, {'ifn': {'3': 6}}, {'recs': [{'k': 1, 'j': 2}]}, {'empty': [1]}, {'none': {}}]
for i, s in enumerate(yes):
    case(f'types-yes-{i}', 'Types', TYPES, TC, [{'state': s}])
for i, s in enumerate(no):
    case(f'types-no-{i}', 'Types', TYPES, TC, [{'state': s}])
case('types-nearest', 'Types', TYPES, TC, [{'state': {'n': 1, 'set': [1, 2], 'fn': {'a': 0, 'b': 1}}}])
ex = os.path.join(src, 'skills/formal-verification/example')
charge = open(os.path.join(ex, 'Charge.tla')).read().rstrip('\n')
chcfg = open(os.path.join(ex, 'Charge.cfg')).read().rstrip('\n')
for t in ['charge-ok', 'charge-double']:
    tr = open(os.path.join(ex, t + '.jsonl')).read()
    case(t, 'Charge', charge, chcfg, tr)
    case(t + '-behavior', 'Charge', charge, chcfg, tr, ['-behavior'])
    case(t + '-broken', 'Charge', charge, open(os.path.join(ex, 'ChargeBroken.cfg')).read().rstrip('\n'), tr)
print(n, 'cases')
