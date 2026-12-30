'use strict';

const fs = require('node:fs');
const fsp = require('node:fs/promises');
const path = require('node:path');
const { createHash, randomUUID } = require('node:crypto');
const { spawn } = require('node:child_process');
const { parseEnv } = require('node:util');
const { Readable, Transform } = require('node:stream');
const { pipeline } = require('node:stream/promises');
const { constants } = require('node:os');

const repository = 'wiothemilo-lang/Umagpbot';
const maxBinaryBytes = 64 * 1024 * 1024;
const downloadHosts = new Set([
  'github.com',
  'release-assets.githubusercontent.com',
  'objects.githubusercontent.com',
  'github-releases.githubusercontent.com',
]);

function allowedDownloadURL(value) {
  const url = new URL(value);
  if (url.protocol !== 'https:' || url.username || url.password ||
      (url.port && url.port !== '443') || !downloadHosts.has(url.hostname)) {
    throw new Error('Dia chi tai binary khong thuoc GitHub Releases duoc cho phep.');
  }
  return url;
}

function prepare(root, options = {}) {
  const platform = options.platform ?? process.platform;
  const arch = options.arch ?? process.arch;
  if (platform !== 'linux' || arch !== 'x64') {
    throw new Error(`Launcher can Linux x64; host hien tai la ${platform}/${arch}.`);
  }
  const env = { ...(options.env ?? process.env) };
  const envFile = path.join(root, '.env');
  if (fs.existsSync(envFile)) {
    const config = parseEnv(fs.readFileSync(envFile, 'utf8'));
    for (const [key, value] of Object.entries(config)) {
      if (env[key] === undefined) env[key] = value;
    }
  }
  const mode = (env.UMAGP_MODE ?? 'check').trim();
  if (!['check', 'live'].includes(mode)) {
    throw new Error('UMAGP_MODE chi nhan check hoac live.');
  }
  if (mode === 'live') {
    if (!env.DISCORD_TOKEN?.trim()) {
      throw new Error('Thieu DISCORD_TOKEN trong .env; chua ket noi Discord.');
    }
    if (!/^[1-9][0-9]{16,19}$/.test(env.GUILD_ID?.trim() ?? '')) {
      throw new Error('Can GUILD_ID cua server Discord thu nghiem de bat live.');
    }
  }

  env.GOMEMLIMIT ||= '512MiB';
  env.GOMAXPROCS ||= '2';
  env.IMAGE_WORKERS ||= '1';
  env.AI_WORKERS ||= '1';
  env.DB_PATH ||= 'data/umagp-trial.db';
  let args = [];
  if (mode === 'check') {
    env.DISCORD_TOKEN = '';
    env.GEMINI_API_KEY = '';
    args = ['--db', 'data/preflight.db', '--check'];
  }

  const release = JSON.parse(fs.readFileSync(path.join(root, 'deploy', 'release.json'), 'utf8'));
  const asset = release.assets?.['linux-x64'];
  if (release.schema_version !== 1 || !/^v\d+\.\d+\.\d+$/.test(release.tag) ||
      release.tag !== `v${release.version}` || asset?.name !== 'umagpbot-linux-amd64' ||
      !/^[a-f0-9]{64}$/.test(asset?.sha256 ?? '')) {
    throw new Error('Manifest phat hanh khong hop le; khong tai hoac chay binary.');
  }
  return {
    mode, env, args, release, asset,
    binary: path.join(root, '.runtime', release.tag, asset.name),
    url: `https://github.com/${repository}/releases/download/${release.tag}/${asset.name}`,
  };
}

async function verifiedFile(file, expectedSHA) {
  try {
    const stat = await fsp.lstat(file);
    if (!stat.isFile() || stat.size === 0 || stat.size > maxBinaryBytes) return false;
    const hash = createHash('sha256');
    for await (const chunk of fs.createReadStream(file)) hash.update(chunk);
    return hash.digest('hex') === expectedSHA;
  } catch (error) {
    if (error.code === 'ENOENT') return false;
    throw error;
  }
}

async function download(url, destination, expectedSHA, options = {}) {
  const fetchImpl = options.fetchImpl ?? fetch;
  const limit = options.maxBytes ?? maxBinaryBytes;
  const signal = AbortSignal.timeout(options.timeoutMs ?? 120000);
  let current = allowedDownloadURL(url);
  let response;
  for (let redirects = 0; redirects <= 5; redirects++) {
    response = await fetchImpl(current.href, {
      redirect: 'manual', signal,
      headers: { 'Accept-Encoding': 'identity', 'User-Agent': 'UmaGP-deploy' },
    });
    if (![301, 302, 303, 307, 308].includes(response.status)) break;
    await response.body?.cancel();
    const location = response.headers.get('location');
    if (!location || redirects === 5) throw new Error('Redirect tai binary khong hop le.');
    current = allowedDownloadURL(new URL(location, current).href);
  }
  if (response.status !== 200 || !response.body) {
    await response.body?.cancel();
    throw new Error(`Tai binary that bai (HTTP ${response.status}); kiem tra ban phat hanh va mang host.`);
  }
  const size = Number(response.headers.get('content-length'));
  if (Number.isFinite(size) && size > limit) {
    await response.body.cancel();
    throw new Error('Binary vuot gioi han dung luong.');
  }
  const hash = createHash('sha256');
  let bytes = 0;
  const check = new Transform({
    transform(chunk, encoding, callback) {
      bytes += chunk.length;
      if (bytes > limit) return callback(new Error('Binary vuot gioi han dung luong.'));
      hash.update(chunk);
      callback(null, chunk);
    },
  });
  let output;
  try {
    const handle = await fsp.open(destination, 'wx', 0o700);
    output = handle.createWriteStream();
  } catch (error) {
    await response.body.cancel();
    throw error;
  }
  try {
    await pipeline(Readable.fromWeb(response.body), check, output, { signal });
    if (bytes === 0 || hash.digest('hex') !== expectedSHA) {
      throw new Error('SHA-256 khong khop; da tu choi binary.');
    }
  } catch (error) {
    await fsp.rm(destination, { force: true });
    throw error;
  }
}

async function reclaimDownloads(plan) {
  const directory = path.dirname(plan.binary);
  const prefix = `${plan.asset.name}.`;
  for (const entry of await fsp.readdir(directory, { withFileTypes: true })) {
    if (!entry.isFile() || !entry.name.startsWith(prefix)) continue;
    const match = entry.name.slice(prefix.length).match(/^([1-9][0-9]*)\.[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}\.download$/);
    if (!match) continue;
    const pid = Number(match[1]);
    if (!Number.isSafeInteger(pid) || pid > 2147483647) continue;
    // One launcher per container. Its PID can be reused after a restart.
    if (pid !== process.pid) {
      try {
        process.kill(pid, 0);
        continue;
      } catch (error) {
        if (error.code !== 'ESRCH') continue;
      }
    }
    await fsp.rm(path.join(directory, entry.name), { force: true });
  }
}

async function ensureBinary(plan, options = {}) {
  await fsp.mkdir(path.dirname(plan.binary), { recursive: true, mode: 0o700 });
  await reclaimDownloads(plan);
  if (await verifiedFile(plan.binary, plan.asset.sha256)) {
    await fsp.chmod(plan.binary, 0o700);
    return;
  }
  const temporary = `${plan.binary}.${process.pid}.${randomUUID()}.download`;
  try {
    await download(plan.url, temporary, plan.asset.sha256, options);
    await fsp.rename(temporary, plan.binary);
    await fsp.chmod(plan.binary, 0o700);
  } finally {
    await fsp.rm(temporary, { force: true });
  }
}

function runChild(plan, root, options = {}) {
  const signalSource = options.signalSource ?? process;
  const spawnImpl = options.spawnImpl ?? spawn;
  return new Promise((resolve, reject) => {
    const child = spawnImpl(plan.binary, plan.args, {
      cwd: root, env: plan.env, stdio: 'inherit', shell: false,
    });
    const onTerm = () => child.kill('SIGTERM');
    const onInt = () => child.kill('SIGINT');
    signalSource.on('SIGTERM', onTerm);
    signalSource.on('SIGINT', onInt);
    const cleanup = () => {
      signalSource.off('SIGTERM', onTerm);
      signalSource.off('SIGINT', onInt);
    };
    child.once('error', (error) => {
      cleanup();
      reject(new Error(`Khong khoi chay duoc binary (${error.code ?? 'unknown'}).`));
    });
    child.once('exit', (code, signal) => {
      cleanup();
      resolve(code ?? (128 + (constants.signals[signal] ?? 1)));
    });
  });
}

async function run(root = path.join(__dirname, '..'), options = {}) {
  try {
    await fsp.copyFile(path.join(root, 'deploy', 'pterodactyl.env.example'),
      path.join(root, '.env'), fs.constants.COPYFILE_EXCL);
    await fsp.chmod(path.join(root, '.env'), 0o600);
  } catch (error) {
    if (error.code !== 'EEXIST') throw error;
  }
  const plan = prepare(root, options);
  const log = options.log ?? console.log;
  log(`[UmaGP] ${plan.release.tag}; mode=${plan.mode}; GOMEMLIMIT=${plan.env.GOMEMLIMIT}`);
  await ensureBinary(plan, options);
  const code = await runChild(plan, root, options);
  if (code === 0 && plan.mode === 'check') {
    log('[UmaGP] UMAGP_CHECK_OK: binary va SQLite hoat dong; chua dang nhap Discord.');
  }
  return code;
}

module.exports = { allowedDownloadURL, prepare, verifiedFile, download, ensureBinary, runChild, run };
