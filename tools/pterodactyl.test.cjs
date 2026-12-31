'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const fsp = require('node:fs/promises');
const os = require('node:os');
const path = require('node:path');
const { createHash, randomUUID } = require('node:crypto');
const { EventEmitter } = require('node:events');
const { spawnSync } = require('node:child_process');
const { allowedDownloadURL, prepare, verifiedFile, download, ensureBinary, runChild, run } = require('../deploy/pterodactyl.cjs');

const payload = Buffer.from('release fixture');
const sha256 = (bytes) => createHash('sha256').update(bytes).digest('hex');
const fixtureSHA = sha256(payload);
const options = { platform: 'linux', arch: 'x64', env: {} };
const { version } = require('../deploy/release.json');
const releaseURL = `https://github.com/wiothemilo-lang/Umagpbot/releases/download/v${version}/umagpbot-linux-amd64`;

function fixture(t, config = '') {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'umagp-launcher-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  fs.mkdirSync(path.join(root, 'deploy'));
  const release = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'deploy', 'release.json'), 'utf8'));
  release.assets['linux-x64'].sha256 = fixtureSHA;
  fs.writeFileSync(path.join(root, 'deploy', 'release.json'), JSON.stringify(release));
  fs.writeFileSync(path.join(root, 'deploy', 'pterodactyl.env.example'), 'UMAGP_MODE=check\n');
  if (config) fs.writeFileSync(path.join(root, '.env'), config);
  return root;
}

test('default check mode clears credentials and uses an isolated database', (t) => {
  const root = fixture(t, 'DISCORD_TOKEN=fixture-token\nGEMINI_API_KEY=fixture-key\nDB_PATH=data/production.db\n');
  const plan = prepare(root, options);
  assert.equal(plan.mode, 'check');
  assert.deepEqual(plan.args, ['--db', 'data/preflight.db', '--check']);
  assert.equal(plan.env.DISCORD_TOKEN, '');
  assert.equal(plan.env.GEMINI_API_KEY, '');
  assert.equal(plan.env.GOMEMLIMIT, '512MiB');
  assert.equal(plan.env.IMAGE_WORKERS, '1');
  assert.equal(plan.url, releaseURL);
});

test('live requires a token and a test server before downloading anything', (t) => {
  const root = fixture(t);
  assert.throws(() => prepare(root, { ...options, env: { UMAGP_MODE: 'live' } }), /DISCORD_TOKEN/);
  for (const guild of ['', '0', 'abc', '123']) {
    assert.throws(() => prepare(root, { ...options, env: { UMAGP_MODE: 'live', DISCORD_TOKEN: 'fixture', GUILD_ID: guild } }), /GUILD_ID/);
  }
});

test('dotenv parsing and host environment precedence match documented behavior', (t) => {
  const root = fixture(t, 'UMAGP_MODE=live\nDISCORD_TOKEN="fixture"\nGUILD_ID=123456789012345678\nGOMEMLIMIT=384MiB\n');
  const live = prepare(root, options);
  assert.equal(live.mode, 'live');
  assert.deepEqual(live.args, []);
  assert.equal(live.env.DISCORD_TOKEN, 'fixture');
  assert.equal(live.env.GOMEMLIMIT, '384MiB');
  assert.equal(live.env.DB_PATH, 'data/umagp-trial.db');
  const check = prepare(root, { ...options, env: { UMAGP_MODE: 'check', GOMEMLIMIT: '640MiB' } });
  assert.equal(check.mode, 'check');
  assert.equal(check.env.GOMEMLIMIT, '640MiB');
});

test('invalid mode, platform, architecture or release manifest is rejected', (t) => {
  const root = fixture(t);
  assert.throws(() => prepare(root, { ...options, arch: 'arm64' }), /Linux x64/);
  assert.throws(() => prepare(root, { ...options, platform: 'win32' }), /Linux x64/);
  assert.throws(() => prepare(root, { ...options, env: { UMAGP_MODE: 'invalid' } }), /UMAGP_MODE/);
  const manifest = path.join(root, 'deploy', 'release.json');
  const valid = fs.readFileSync(manifest, 'utf8');
  for (const field of ['tag', 'version', 'schema_version', 'assetName', 'sha']) {
    const value = JSON.parse(valid);
    if (field === 'tag') value.tag = '../../v2.0.1';
    if (field === 'version') value.version = '99.0.0';
    if (field === 'schema_version') value.schema_version = 9;
    if (field === 'assetName') value.assets['linux-x64'].name = '../../index.js';
    if (field === 'sha') value.assets['linux-x64'].sha256 = 'invalid';
    fs.writeFileSync(manifest, JSON.stringify(value));
    assert.throws(() => prepare(root, options), /Manifest/);
  }
});

test('download URLs require HTTPS and approved GitHub asset hosts', () => {
  assert.equal(allowedDownloadURL(releaseURL).hostname, 'github.com');
  for (const url of ['http://github.com/file', 'https://github.com.evil.test/file', 'https://127.0.0.1/file', 'https://github.com:444/file', 'https://user:secret@github.com/file']) {
    assert.throws(() => allowedDownloadURL(url), /GitHub/);
  }
});

test('download follows an approved redirect and verifies bytes before use', async (t) => {
  const root = fixture(t);
  const target = path.join(root, 'binary');
  const calls = [];
  await download(releaseURL, target, fixtureSHA, {
    fetchImpl: async (url, init) => {
      calls.push({ url, init });
      return calls.length === 1
        ? new Response(null, { status: 302, headers: { location: 'https://release-assets.githubusercontent.com/file' } })
        : new Response(payload);
    },
  });
  assert.equal(calls.length, 2);
  assert.equal(calls[0].init.redirect, 'manual');
  assert.equal(calls[0].init.headers.Authorization, undefined);
  assert.deepEqual(fs.readFileSync(target), payload);
  assert.equal(await verifiedFile(target, fixtureSHA), true);
});

test('redirects to other hosts and redirect loops are rejected', async (t) => {
  const root = fixture(t);
  for (const location of ['https://127.0.0.1/file', 'http://github.com/file', releaseURL]) {
    let calls = 0;
    await assert.rejects(download(releaseURL, path.join(root, 'binary'), fixtureSHA, {
      fetchImpl: async () => {
        calls++;
        return new Response(null, { status: 302, headers: { location } });
      },
    }), /GitHub|Redirect/);
    assert.ok(calls <= 6);
    assert.equal(fs.existsSync(path.join(root, 'binary')), false);
  }
});

test('HTTP failure, empty body, oversized content and hash mismatch leave no binary', async (t) => {
  const root = fixture(t);
  const target = path.join(root, 'binary');
  for (const makeResponse of [
    () => new Response('missing', { status: 404 }),
    () => new Response(''),
    () => new Response('wrong'),
    () => new Response(payload, { headers: { 'content-length': '999' } }),
    () => new Response(Buffer.alloc(20)),
  ]) {
    await assert.rejects(download(releaseURL, target, fixtureSHA, {
      fetchImpl: async () => makeResponse(), maxBytes: payload.length,
    }));
    assert.equal(fs.existsSync(target), false);
  }
});

test('an existing destination is never removed or overwritten by the downloader', async (t) => {
  const root = fixture(t);
  const target = path.join(root, 'existing');
  fs.writeFileSync(target, 'keep');
  await assert.rejects(download(releaseURL, target, fixtureSHA, { fetchImpl: async () => new Response(payload) }), { code: 'EEXIST' });
  assert.equal(fs.readFileSync(target, 'utf8'), 'keep');
});

test('cache is verified each time and damaged content is replaced after verification', async (t) => {
  const root = fixture(t);
  const plan = prepare(root, options);
  let calls = 0;
  const fetchImpl = async () => { calls++; return new Response(payload); };
  await ensureBinary(plan, { fetchImpl });
  await ensureBinary(plan, { fetchImpl });
  assert.equal(calls, 1);
  fs.writeFileSync(plan.binary, 'modified');
  await ensureBinary(plan, { fetchImpl });
  assert.equal(calls, 2);
  assert.deepEqual(fs.readFileSync(plan.binary), payload);
  assert.deepEqual(fs.readdirSync(path.dirname(plan.binary)), [plan.asset.name]);
});

test('failed replacement cannot execute damaged cache and cleans temporary files', async (t) => {
  const root = fixture(t);
  const plan = prepare(root, options);
  fs.mkdirSync(path.dirname(plan.binary), { recursive: true });
  fs.writeFileSync(plan.binary, 'damaged');
  await assert.rejects(ensureBinary(plan, { fetchImpl: async () => new Response('wrong') }), /SHA-256/);
  assert.equal(fs.readFileSync(plan.binary, 'utf8'), 'damaged');
  assert.deepEqual(fs.readdirSync(path.dirname(plan.binary)), [plan.asset.name]);
});

test('startup reclaims abandoned downloads before retrying and when cache is valid', async (t) => {
  const root = fixture(t);
  const plan = prepare(root, options);
  const directory = path.dirname(plan.binary);
  fs.mkdirSync(directory, { recursive: true });
  const exited = spawnSync(process.execPath, ['-e', 'process.stdout.write(String(process.pid))'], { encoding: 'utf8' });
  assert.equal(exited.status, 0, exited.stderr);
  const deadPID = Number(exited.stdout);
  const preserved = [
    'notes.download',
    `${plan.asset.name}.${process.ppid}.${randomUUID()}.download`,
    `${plan.asset.name}.invalid.download`,
  ];
  for (const name of preserved) fs.writeFileSync(path.join(directory, name), 'keep');
  const subdirectory = `${plan.asset.name}.${deadPID}.${randomUUID()}.download`;
  fs.mkdirSync(path.join(directory, subdirectory));
  for (let attempt = 0; attempt < 2; attempt++) {
    // Container restarts can reuse the launcher's PID for a previous download.
    for (const pid of [deadPID, process.pid]) {
      fs.writeFileSync(`${plan.binary}.${pid}.${randomUUID()}.download`, 'partial');
    }
    await ensureBinary(plan, {
      fetchImpl: async () => {
        assert.equal(attempt, 0, 'valid cache should not need a network request');
        return new Response(payload);
      },
    });
    assert.deepEqual(fs.readdirSync(directory).sort(), [...preserved, subdirectory, plan.asset.name].sort());
    assert.deepEqual(fs.readFileSync(plan.binary), payload);
  }
});

test('download timeout cancels a stalled request', async (t) => {
  const root = fixture(t);
  let cancelled = false;
  await assert.rejects(download(releaseURL, path.join(root, 'binary'), fixtureSHA, {
    timeoutMs: 20,
    fetchImpl: (url, { signal }) => new Promise((resolve, reject) => {
      const keepAlive = setTimeout(() => reject(new Error('timeout did not cancel')), 2000);
      signal.addEventListener('abort', () => {
        cancelled = true;
        clearTimeout(keepAlive);
        reject(signal.reason);
      }, { once: true });
    }),
  }), { name: 'TimeoutError' });
  assert.equal(cancelled, true);
  assert.equal(fs.existsSync(path.join(root, 'binary')), false);
});

test('an interrupted response body leaves no partial executable', async (t) => {
  const root = fixture(t);
  const target = path.join(root, 'binary');
  const body = new ReadableStream({
    start(controller) {
      controller.enqueue(new Uint8Array([1, 2, 3]));
      controller.error(new Error('fixture stream interrupted'));
    },
  });
  await assert.rejects(download(releaseURL, target, fixtureSHA, {
    fetchImpl: async () => new Response(body),
  }), /interrupted/);
  assert.equal(fs.existsSync(target), false);
});

test('child receives stop signals, exit status propagates and listeners are removed', async () => {
  const signals = new EventEmitter();
  const child = new EventEmitter();
  const killed = [];
  child.kill = (signal) => killed.push(signal);
  let spawnOptions;
  const result = runChild({ binary: '/fixture', args: ['--check'], env: {} }, '/root', {
    signalSource: signals,
    spawnImpl: (file, args, supplied) => { spawnOptions = supplied; return child; },
  });
  signals.emit('SIGTERM');
  signals.emit('SIGINT');
  child.emit('exit', null, 'SIGTERM');
  assert.equal(await result, 128 + os.constants.signals.SIGTERM);
  assert.deepEqual(killed, ['SIGTERM', 'SIGINT']);
  assert.equal(spawnOptions.shell, false);
  assert.equal(signals.listenerCount('SIGTERM'), 0);
  assert.equal(signals.listenerCount('SIGINT'), 0);
});

test('spawn errors are reported without credentials and listeners are removed', async () => {
  const signals = new EventEmitter();
  const child = new EventEmitter();
  const result = runChild({ binary: '/fixture', args: [], env: {} }, '/root', {
    signalSource: signals, spawnImpl: () => child,
  });
  child.emit('error', Object.assign(new Error('private fixture'), { code: 'EACCES' }));
  await assert.rejects(result, (error) => error.message.includes('EACCES') && !error.message.includes('private fixture'));
  assert.equal(signals.listenerCount('SIGTERM'), 0);
});

test('first launch creates a private env template and repeated launches preserve it', async (t) => {
  const root = fixture(t);
  const child = new EventEmitter();
  const signals = new EventEmitter();
  const spawnImpl = () => { queueMicrotask(() => child.emit('exit', 0, null)); return child; };
  const logs = [];
  const runOptions = { ...options, signalSource: signals, spawnImpl, log: (text) => logs.push(text), fetchImpl: async () => new Response(payload) };
  assert.equal(await run(root, runOptions), 0);
  assert.ok(logs.some((text) => text.includes('UMAGP_CHECK_OK')));
  assert.equal(fs.readFileSync(path.join(root, '.env'), 'utf8'), 'UMAGP_MODE=check\n');
  if (process.platform === 'linux') {
    assert.equal(fs.statSync(path.join(root, '.env')).mode & 0o777, 0o600);
    const plan = prepare(root, options);
    assert.equal(fs.statSync(plan.binary).mode & 0o777, 0o700);
  }
  fs.writeFileSync(path.join(root, '.env'), 'UMAGP_MODE=check\n# keep my settings\n');
  assert.equal(await run(root, runOptions), 0);
  assert.equal(fs.readFileSync(path.join(root, '.env'), 'utf8'), 'UMAGP_MODE=check\n# keep my settings\n');
});

test('real Linux binary runs through the launcher with SQLite and verified cache', {
  skip: process.platform !== 'linux' || !process.env.UMAGP_INTEGRATION_BINARY,
}, async (t) => {
  const root = fixture(t);
  const source = path.resolve(process.env.UMAGP_INTEGRATION_BINARY);
  for (const file of ['index.js', 'deploy/pterodactyl.cjs', 'deploy/pterodactyl.env.example']) {
    fs.copyFileSync(path.join(__dirname, '..', file), path.join(root, file));
  }
  const manifestPath = path.join(root, 'deploy', 'release.json');
  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
  manifest.assets['linux-x64'].sha256 = sha256(fs.readFileSync(source));
  fs.writeFileSync(manifestPath, JSON.stringify(manifest));
  const plan = prepare(root, options);
  fs.mkdirSync(path.dirname(plan.binary), { recursive: true });
  fs.copyFileSync(source, plan.binary);
  for (let attempt = 0; attempt < 2; attempt++) {
    const result = spawnSync(process.execPath, [path.join(root, 'index.js')], {
      cwd: root, env: { ...process.env, UMAGP_MODE: 'check' }, encoding: 'utf8', timeout: 20000,
    });
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /UMAGP_CHECK_OK/);
    assert.ok(result.stdout.includes(`"version":"${manifest.version}"`));
    assert.match(result.stdout, /"commands":88\b/);
    assert.match(result.stdout, /"new_features":48\b/);
    assert.match(result.stdout, /"profiles":0/);
    assert.match(result.stdout, /"discord_token_configured":false/);
    assert.ok(fs.existsSync(path.join(root, 'data', 'preflight.db')));
    assert.equal(fs.existsSync(path.join(root, 'data', 'umagp-trial.db')), false);
  }
  assert.equal(await verifiedFile(plan.binary, manifest.assets['linux-x64'].sha256), true);
});
