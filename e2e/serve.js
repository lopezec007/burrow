// Brings up what the browser tests run against (see playwright.config.js):
// a reset database, the portal, the stand-in app and a stand-in updater.
// Everything it starts ends with it.
import { execFileSync, spawn } from 'node:child_process';
import { existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync, appendFileSync } from 'node:fs';
import { join } from 'node:path';

const DSN = process.env.BURROW_E2E_DATABASE_URL;
const PORT = process.env.BURROW_E2E_PORT;
const DIR = process.env.BURROW_E2E_DIR;
// Each browser's run has an installation of its own: this one's users are in this schema.
const SCHEMA = process.env.BURROW_E2E_SCHEMA || 'core';
const root = join(import.meta.dirname, '..');

const apps = join(DIR, 'apps.d');
const update = join(DIR, 'update');
for (const d of [apps, join(update, 'requests'), join(update, 'status'), join(update, 'log'), join(update, 'notes')]) mkdirSync(d, { recursive: true });

const go = (...args) => execFileSync('go', args, { cwd: root, stdio: 'inherit' });
go('run', './cmd/devtool', 'reset', DSN, SCHEMA);
go('build', '-o', join(DIR, 'burrow'), '.');
go('build', '-o', join(DIR, 'fakeapp'), './e2e/fakeapp');
// The portal's next release (the version in main.go, one patch on), for the
// stand-in updater to install: the same source but for that version.
const portal = `v${/\bVersion\s*=\s*"([^"]+)"/.exec(readFileSync(join(root, 'main.go'), 'utf8'))[1]}`;
const portalNext = portal.replace(/\d+$/, (n) => String(Number(n) + 1));
writeFileSync(join(DIR, 'main-next.go'), readFileSync(join(root, 'main.go'), 'utf8').replace(/(\bVersion\s*=\s*")[^"]+(")/, `$1${portalNext.slice(1)}$2`));
writeFileSync(join(DIR, 'overlay.json'), JSON.stringify({ Replace: { [join(root, 'main.go')]: join(DIR, 'main-next.go') } }));
go('build', '-overlay', join(DIR, 'overlay.json'), '-o', join(DIR, 'burrow-next'), '.');

// The registry, as an app's installer would leave it.
const sock = join(DIR, 'fake.sock');
writeFileSync(join(apps, 'fake.conf'), [
  'NAME=fake', 'TITLE=Fake', 'DESCRIPTION="A stand-in app"', `SOCKET=${sock}`, 'UNIT=fake.service',
  'TOKEN_PATHS="/api/v1/"', 'ORDER=10', '',
].join('\n'));
writeFileSync(join(apps, 'fake.svg'),
  "<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16'><rect width='16' height='16' rx='3' fill='#2a7f7a'/><circle cx='8' cy='8' r='4' fill='white'/></svg>\n");
writeFileSync(join(DIR, 'burrow.conf'), `NAME=burrow\nUNIT=burrow.service\nBINARY=${join(DIR, 'burrow')}\nREPO=${root}\n`);

const children = [];
function start(cmd, args) {
  const child = spawn(cmd, args, { stdio: 'inherit' });
  children.push(child);
  child.on('exit', (code) => { if (code && !stopping) { console.error(`${cmd} exited with ${code}`); stop(1); } });
  return child;
}
let stopping = false;
function stop(code = 0) {
  stopping = true;
  for (const c of children) c.kill('SIGTERM');
  setTimeout(() => process.exit(code), 300);
}
process.on('SIGTERM', () => stop());
process.on('SIGINT', () => stop());

const versionFile = join(DIR, 'fake.version');
start(join(DIR, 'fakeapp'), ['-addr', `unix:${sock}`, '-db', DSN, '-schema', SCHEMA, '-version-file', versionFile]);
const portalArgs = [
  '-addr', `127.0.0.1:${PORT}`, '-http-addr', 'off', '-db', DSN, '-schema', SCHEMA,
  '-tls-dir', join(DIR, 'tls'), '-backup-dir', 'off',
  '-apps-dir', apps, '-conf', join(DIR, 'burrow.conf'), '-update-dir', update,
];
let portalChild = start(join(DIR, 'burrow'), portalArgs);
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

// The portal's installer restarts it: it is down for a moment, then the new
// binary answers (the next release's, when that is what was installed).
async function restartPortal(version) {
  const old = portalChild;
  await new Promise((done) => { old.once('exit', done); old.kill('SIGTERM'); });
  children.splice(children.indexOf(old), 1);
  await sleep(2500);
  portalChild = start(join(DIR, version === portalNext ? 'burrow-next' : 'burrow'), portalArgs);
}

// ---------------------------------------------------------------- the stand-in updater
//
// What deploy/update.sh does on a server, without doing any of it: a request
// file is taken, the status says "checking" or "installing" for a moment, and
// then the answer is there. The newest release of the stand-in app is v1.1.0
// (or what the file fake.latest says: a test tags a new one) and of the
// portal the version it runs (or what burrow.latest says); "installing" the
// app writes the version file it reports, "installing" the portal restarts
// it, and an install fails while the file <name>.fail exists. An "installed"
// request is what an installer run by hand leaves: what is installed is then
// what the app runs, and it is checked. As the real one, it takes all the
// requests there are, the portal's first, and runs them one after the other
// up to an install: what comes after that is put back for its next run.
// Release notes are left as the real one leaves them (notes/<name>.txt after
// each fetch, <name>.last.txt after an install), their records ("r TAG
// SUBJECT", "c LINE") being what the file <name>.notes says: a test writes
// what the tags and the CHANGELOG.md would have said.
const LATEST = { fake: 'v1.1.0', burrow: portal };
const latestOf = (name) => {
  try { return readFileSync(join(DIR, `${name}.latest`), 'utf8').trim() || LATEST[name]; } catch { return LATEST[name]; }
};
const installed = { fake: 'v1.0.0', burrow: portal };
const now = () => new Date().toISOString().replace(/\.\d+Z$/, 'Z');
const last = {};
function status(name, patch) {
  last[name] = { name, state: 'idle', installed: installed[name] || '', latest: '', checked_utc: '', updated_utc: '', message: '', ...last[name], ...patch };
  const file = join(update, 'status', `${name}.json`);
  writeFileSync(`${file}.tmp`, JSON.stringify(last[name]));
  renameSync(`${file}.tmp`, file); // atomically, as the real one does
}
function notes(name, from, to, suffix = '') {
  let records = '';
  try { records = readFileSync(join(DIR, `${name}.notes`), 'utf8'); } catch { /* none: no tags' subjects, no changelog */ }
  const file = join(update, 'notes', `${name}${suffix}.txt`);
  writeFileSync(`${file}.tmp`, `to ${to}\nfrom ${from}\n${records}`);
  renameSync(`${file}.tmp`, file);
}
async function handle(action, name) {
  const log = join(update, 'log', `${name}.log`);
  if (action === 'check' || action === 'installed') {
    writeFileSync(log, `==> ${action} ${name}\n`);
    const patch = {};
    if (action === 'installed') {
      const before = installed[name];
      installed[name] = name === 'fake' ? `v${existsSync(versionFile) ? readFileSync(versionFile, 'utf8').trim() : '1.0.0'}` : portal;
      if (installed[name] !== before) notes(name, before, installed[name], '.last');
      Object.assign(patch, { installed: installed[name], updated_utc: now(), message: `deploy/install.sh installed ${installed[name]}` });
    }
    status(name, { state: 'checking', message: '', ...patch });
    await sleep(500);
    appendFileSync(log, `latest tag: ${latestOf(name)}\n`);
    notes(name, installed[name], latestOf(name));
    status(name, { state: 'idle', latest: latestOf(name), checked_utc: now() });
    return;
  }
  const latest = latestOf(name);
  writeFileSync(log, `==> installing ${name} ${latest}\n`);
  notes(name, installed[name], latest);
  status(name, { state: 'installing', latest, message: '' });
  await sleep(2000); // longer than the page's quick poll (1.5s), so that it sees it, as it would a real build
  if (existsSync(join(DIR, `${name}.fail`))) {
    appendFileSync(log, `built dist/${name}\n${name}.service is not running; putting the previous binary back\n`);
    status(name, { state: 'failed', latest, checked_utc: now(), message: `deploy/install.sh of ${name} ${latest} failed (the log has its output); what was running before is still installed, or was put back` });
    return;
  }
  if (name === 'fake') writeFileSync(versionFile, latest.slice(1));
  if (name === 'burrow') await restartPortal(latest);
  notes(name, installed[name], latest, '.last');
  installed[name] = latest;
  appendFileSync(log, `built dist/${name}\ninstalled ${latest}\n`);
  status(name, { state: 'idle', installed: latest, latest, checked_utc: now(), updated_utc: now(), message: `installed ${latest}` });
}
// One run: every request there is (each removed first), the portal's first.
async function run() {
  const dir = join(update, 'requests');
  if (!existsSync(dir)) return;
  const want = new Map();
  for (const file of readdirSync(dir)) {
    const m = /^(check|install|installed)-([a-z][a-z0-9-]{0,30})$/.exec(file);
    rmSync(join(dir, file), { force: true });
    if (!m || !(m[2] === 'burrow' || existsSync(join(apps, `${m[2]}.conf`)))) continue;
    const had = want.get(m[2]);
    if (had === 'install' || (had === 'installed' && m[1] === 'check')) continue; // an install includes the check
    want.set(m[2], m[1]);
  }
  const order = [...want.keys()].sort((a, b) => (b === 'burrow') - (a === 'burrow'));
  for (const [i, name] of order.entries()) {
    if (want.get(name) === 'install') {
      for (const rest of order.slice(i + 1)) writeFileSync(join(dir, `${want.get(rest)}-${rest}`), '');
      await handle('install', name);
      return;
    }
    await handle(want.get(name), name);
  }
}
let running = false; // one run at a time, as the real one's lock
setInterval(async () => {
  if (running) return;
  running = true;
  try { await run(); } catch (e) { console.error('stand-in updater:', e); } finally { running = false; }
}, 150);
