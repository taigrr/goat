// Materializes the everystate (MIT) test inputs into testdata/upstream/ as self-contained
// cases: one directory per case with its modules, a .cfg and case.json {spec, cfg, args, env}.
// Only test inputs (.tla/.cfg/data) are copied; no upstream source code.
//
// usage: node tools/extract-corpus.mjs /path/to/everystate-src [outdir]
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const src = path.resolve(process.argv[2] ?? '/tmp/research-everystate/src');
const out = path.resolve(process.argv[3] ?? path.join(import.meta.dirname, '../testdata/upstream'));
const T = path.join(src, 'test');
fs.rmSync(out, { recursive: true, force: true });
fs.mkdirSync(out, { recursive: true });
fs.copyFileSync(path.join(src, 'LICENSE'), path.join(out, 'LICENSE'));

let n = 0;
function emit(group, name, files, spec, cfg, args = [], env = undefined) {
  const dir = path.join(out, group, name);
  fs.mkdirSync(dir, { recursive: true });
  for (const [f, body] of Object.entries(files)) {
    fs.mkdirSync(path.dirname(path.join(dir, f)), { recursive: true });
    if (typeof body === 'string') fs.writeFileSync(path.join(dir, f), body);
    else fs.cpSync(body.path, path.join(dir, f), { recursive: true });
  }
  const c = { spec, cfg, args };
  if (env) c.env = env;
  fs.writeFileSync(path.join(dir, 'case.json'), JSON.stringify(c, null, 1) + '\n');
  n++;
}
const file = p => ({ path: p });
const read = p => fs.readFileSync(p, 'utf8');

// regress cases
const { cases } = await import(pathToFileURL(path.join(T, 'regress/cases.mjs')));
for (const c of cases) {
  const files = {};
  let mod;
  if (c.tla) { mod = /MODULE\s+(\w+)/.exec(c.tla)[1]; files[mod + '.tla'] = c.tla; }
  else { mod = path.basename(c.file, '.tla'); files[mod + '.tla'] = read(path.join(T, 'regress', c.file)); }
  for (const a of c.also ?? []) files[path.basename(a)] = read(path.join(T, 'regress', a));
  const cfgText = c.cfg ?? read(path.join(T, 'regress', (c.file ?? '').replace(/\.tla$/, '.cfg')));
  files[mod + '.cfg'] = cfgText;
  emit('regress', c.name, files, mod + '.tla', mod + '.cfg');
}

// liveness
const live = n => read(path.join(T, 'liveness', n + '.tla'));
for (const k of [3, 17, 24, 40])
  emit('liveness', `ManyFair-K${k}`, { 'ManyFair.tla': live('ManyFair'), 'ManyFair.cfg': `SPECIFICATION Spec\nCONSTANT K = ${k}\nPROPERTY Done\nCHECK_DEADLOCK FALSE\n` }, 'ManyFair.tla', 'ManyFair.cfg');
for (const p of ['P1', 'P2', 'P3', 'P4', 'P5', 'P6', 'P7'])
  emit('liveness', `HandFair-${p}`, { 'HandFair.tla': live('HandFair'), 'HandFair.cfg': `SPECIFICATION Spec\nCONSTANT K = 2\nPROPERTY ${p}\nCHECK_DEADLOCK FALSE\n` }, 'HandFair.tla', 'HandFair.cfg');
for (const [prop, k, m] of [['Stable', 3, 3], ['Flips', 3, 3], ['Toggle', 3, 3]])
  for (const ln of ['final', 'default'])
    emit('liveness', `LnShallow-${prop}-${ln}`, { 'LnShallow.tla': live('LnShallow'), 'LnShallow.cfg': `CONSTANTS K = ${k}\nM = ${m}\nSPECIFICATION Spec\nPROPERTY ${prop}\n` }, 'LnShallow.tla', 'LnShallow.cfg', ['-lncheck', ln]);
for (const spec of ['Unbounded', 'Spec', 'Fair'])
  emit('liveness', `SafetyShaped-${spec}`, { 'SafetyShaped.tla': live('SafetyShaped'), 'SafetyShaped.cfg': `SPECIFICATION ${spec}\nPROPERTY NeverThree\nCHECK_DEADLOCK FALSE\n` }, 'SafetyShaped.tla', 'SafetyShaped.cfg');

// workers (the configurations of test/workers.mjs, run sequentially here)
{
  const base = read(path.join(T, 'workers/Base.tla'));
  const C = ['CONSTANTS N = 40', 'P = {p1, p2, p3}'], S = ['CONSTANTS N = 12', 'P = {p1, p2}'];
  const wc = [
    ['ok', [...C, 'INIT Init', 'NEXT Next', 'INVARIANT TypeOK']],
    ['invariant', [...C, 'INIT Init', 'NEXT Next', 'INVARIANT TypeOK Bad']],
    ['symmetry', [...C, 'INIT Init', 'NEXT Next', 'INVARIANT TypeOK Bad', 'SYMMETRY Perms']],
    ['symmetry-ok', [...C, 'INIT Init', 'NEXT Next', 'INVARIANT TypeOK', 'SYMMETRY Perms']],
    ['view', [...C, 'INIT Init', 'NEXT Next', 'INVARIANT TypeOK', 'VIEW View']],
    ['constraints-alias', [...C, 'INIT Init', 'NEXT Next', 'INVARIANT TypeOK Bad', 'CONSTRAINT Cons', 'ACTION_CONSTRAINT ACons', 'ALIAS Al']],
    ['constraints-ok', [...C, 'INIT Init', 'NEXT Next', 'INVARIANT TypeOK', 'CONSTRAINT Cons', 'ACTION_CONSTRAINT ACons']],
    ['many-init', [...S, 'INIT ManyInit', 'NEXT Next', 'INVARIANT TypeOK', 'CONSTRAINT Cons']],
    ['bad-init', [...S, 'INIT BadInit', 'NEXT Next', 'INVARIANT InitInv']],
    ['deadlock', [...S, 'INIT Init', 'NEXT DeadNext']],
    ['error', [...S, 'INIT Init', 'NEXT ErrNext', 'INVARIANT TypeOK']],
    ['incomplete', [...S, 'INIT Init', 'NEXT PartNext', 'CHECK_DEADLOCK FALSE']],
    ['action-property', [...S, 'INIT Init', 'NEXT Next', 'PROPERTY ActProp']],
    ['level', [...S, 'INIT Init', 'NEXT LevelNext', 'INVARIANT TypeOK LevelInv']],
    ['subset-value', [...S, 'INIT Init', 'NEXT SubNext', 'CHECK_DEADLOCK FALSE']],
    ['liveness', [...S, 'SPECIFICATION Spec', 'PROPERTY Live']],
    ['liveness-view', [...S, 'SPECIFICATION Spec', 'PROPERTY Live', 'VIEW View']],
    ['liveness-symmetry', [...S, 'SPECIFICATION Spec', 'PROPERTY Live', 'SYMMETRY Perms']],
    ['rare-print', [...S, 'INIT Init', 'NEXT RarePrintNext', 'INVARIANT TypeOK']],
    ['rare-new-string', [...S, 'INIT Init', 'NEXT RareStrNext', 'INVARIANT TypeOK']],
    ['print', ['CONSTANTS N = 6', 'P = {p1}', 'INIT Init', 'NEXT PrintNext', 'INVARIANT TypeOK']],
    ['tlcset', [...S, 'INIT Init', 'NEXT SetNext', 'INVARIANT TypeOK']],
    ['tlcget-register', [...S, 'INIT Init', 'NEXT RegNext', 'INVARIANT TypeOK']],
    ['tlcget-statistics', [...S, 'INIT Init', 'NEXT StatNext', 'INVARIANT TypeOK']],
    ['new-string', [...S, 'INIT Init', 'NEXT StrNext', 'CHECK_DEADLOCK FALSE']],
    ['predicate-set-value', [...S, 'INIT Init', 'NEXT FiltNext', 'CHECK_DEADLOCK FALSE']],
  ];
  for (const [name, lines] of wc) emit('workers', name, { 'Base.tla': base, 'Base.cfg': lines.join('\n') + '\n' }, 'Base.tla', 'Base.cfg');
}

// community fixtures (need the data directory and an environment)
{
  const ENV = { SOME_TEST_ENV_VAR: 'TLCFTW', 'SOME-TEST-ENV-VAR': 'TLCFTW', SOME_TEST_ENV_VAR_N23: '23' };
  const cdir = path.join(T, 'community');
  for (const spec of ['SequencesExtFixture', 'FoldsFixture', 'MiscFixture', 'GraphsFixture', 'UndirectedGraphsFixture', 'JsonFixture']) {
    emit('community', spec, { [spec + '.tla']: file(path.join(cdir, spec + '.tla')), [spec + '.cfg']: file(path.join(cdir, spec + '.cfg')), data: file(path.join(cdir, 'data')), 'build/json/.keep': '' }, spec + '.tla', spec + '.cfg', [], ENV);
  }
  const off = path.join(cdir, 'official/tests');
  for (const spec of ['SequencesExtTests', 'FoldsTests', 'BagsExtTests', 'BitwiseTests', 'CombinatoricsTests', 'DyadicRationalsTests', 'GraphsTests', 'StatisticsTests',
    'UndirectedGraphsTests', 'CSVTests', 'JsonTests', 'VectorClocksTests', 'FiniteSetsExtTests', 'FunctionsTests', 'RelationTests']) {
    const files = { 'build/tests/.keep': '', 'build/json/.keep': '', 'target/json/.keep': '' };
    for (const f of fs.readdirSync(off)) files['tests/' + f] = file(path.join(off, f));
    emit('community-official', spec, files, 'tests/' + spec + '.tla', 'tests/' + spec + '.cfg', [], ENV);
  }
}

// conform's TwoPhase as a plain model check, and the examples
emit('misc', 'TwoPhase', { 'TwoPhase.tla': file(path.join(T, 'conform/TwoPhase.tla')), 'TCommit.tla': file(path.join(T, 'conform/TCommit.tla')), 'TwoPhase.cfg': file(path.join(T, 'conform/TwoPhase.cfg')) }, 'TwoPhase.tla', 'TwoPhase.cfg');
for (const ex of ['Counter', 'Store'])
  emit('examples', ex, { [ex + '.tla']: file(path.join(src, 'examples', ex + '.tla')), [ex + '.cfg']: file(path.join(src, 'examples', ex + '.cfg')) }, ex + '.tla', ex + '.cfg');
emit('cli', 'ActionName', {
  'ActionName.tla': "---- MODULE ActionName ----\nEXTENDS Naturals\nVARIABLE n\nRun(update) == n < 2 /\\ n' = n + 1\nRunWithUpdate == Run(TRUE)\nNext == RunWithUpdate\nInit == n = 0\nSmall == n < 1\n====\n",
  'ActionName.cfg': 'INIT Init\nNEXT Next\nINVARIANT Small\nCHECK_DEADLOCK FALSE\n',
}, 'ActionName.tla', 'ActionName.cfg');
console.log(`${n} cases written to ${out}`);
