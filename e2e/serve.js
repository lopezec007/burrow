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
for (const d of [apps, join(update, 'requests'), join(update, 'status'), join(update, 'log')]) mkdirSync(d, { recursive: true });

const go = (...args) => execFileSync('go', args, { cwd: root, stdio: 'inherit' });
go('run', './cmd/devtool', 'reset', DSN, SCHEMA);
go('build', '-o', join(DIR, 'burrow'), '.');
go('build', '-o', join(DIR, 'fakeapp'), './e2e/fakeapp');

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
start(join(DIR, 'burrow'), [
  '-addr', `127.0.0.1:${PORT}`, '-http-addr', 'off', '-db', DSN, '-schema', SCHEMA,
  '-tls-dir', join(DIR, 'tls'), '-backup-dir', 'off',
  '-apps-dir', apps, '-conf', join(DIR, 'burrow.conf'), '-update-dir', update,
]);

// ---------------------------------------------------------------- the stand-in updater
//
// What deploy/update.sh does on a server, without doing any of it: a request
// file is taken, the status says "checking" or "installing" for a moment, and
// then the answer is there. The newest release of the stand-in app is v1.1.0
// (or what the file fake.latest says: a test tags a new one) and of the
// portal the version it runs; "installing" the app writes the version file
// it reports. An "installed" request is what an installer run by hand
// leaves: what is installed is then what the app runs, and it is checked.
const portal = `v${/\bVersion\s*=\s*"([^"]+)"/.exec(readFileSync(join(root, 'main.go'), 'utf8'))[1]}`;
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
function handle(action, name) {
  const log = join(update, 'log', `${name}.log`);
  if (action === 'check' || action === 'installed') {
    writeFileSync(log, `==> ${action} ${name}\n`);
    const patch = {};
    if (action === 'installed') {
      installed[name] = name === 'fake' ? `v${existsSync(versionFile) ? readFileSync(versionFile, 'utf8').trim() : '1.0.0'}` : portal;
      Object.assign(patch, { installed: installed[name], updated_utc: now(), message: `deploy/install.sh installed ${installed[name]}` });
    }
    status(name, { state: 'checking', message: '', ...patch });
    setTimeout(() => {
      appendFileSync(log, `latest tag: ${latestOf(name)}\n`);
      status(name, { state: 'idle', latest: latestOf(name), checked_utc: now() });
    }, 500);
    return;
  }
  const latest = latestOf(name);
  writeFileSync(log, `==> installing ${name} ${latest}\n`);
  status(name, { state: 'installing', latest, message: '' });
  setTimeout(() => {
    if (name === 'fake') writeFileSync(versionFile, latest.slice(1));
    installed[name] = latest;
    appendFileSync(log, `built dist/${name}\ninstalled ${latest}\n`);
    status(name, { state: 'idle', installed: latest, checked_utc: now(), updated_utc: now(), message: `installed ${latest}` });
  }, 1200);
}
setInterval(() => {
  const dir = join(update, 'requests');
  if (!existsSync(dir)) return;
  for (const file of readdirSync(dir)) {
    const m = /^(check|install|installed)-([a-z][a-z0-9-]{0,30})$/.exec(file);
    rmSync(join(dir, file), { force: true });
    if (m && (m[2] === 'burrow' || existsSync(join(apps, `${m[2]}.conf`)))) handle(m[1], m[2]);
  }
}, 150);
