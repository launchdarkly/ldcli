#!/usr/bin/env node
// Launcher for the ldcli binary in the npm package.
//
// The package does not hold the binary. The postinstall step downloads it into
// npm/bin. If npm ran with install scripts turned off, this launcher downloads it
// on the first run. Then it runs the binary with the same arguments and exit status.
//
// The download comes from the GitHub release for this package version. The
// launcher compares its SHA-256 with the checksums file of the same release.
'use strict';

const crypto = require('crypto');
const fs = require('fs');
const os = require('os');
const path = require('path');
const zlib = require('zlib');
const { spawnSync } = require('child_process');

const pkg = require('../package.json');

const RELEASE_URL = 'https://github.com/launchdarkly/ldcli/releases/download';
const OS_NAMES = { darwin: 'darwin', linux: 'linux', win32: 'windows' };
const ARCH_NAMES = { x64: 'amd64', arm64: 'arm64', ia32: '386' };

function exeName() {
  return process.platform === 'win32' ? 'ldcli.exe' : 'ldcli';
}

function target() {
  const goos = OS_NAMES[process.platform];
  const goarch = ARCH_NAMES[process.arch];
  if (!goos || !goarch || (goos === 'darwin' && goarch === '386')) {
    throw new Error(
      `ldcli has no release for ${process.platform}/${process.arch}. ` +
        'Get a binary from https://github.com/launchdarkly/ldcli/releases.',
    );
  }
  return `${goos}_${goarch}`;
}

// The package folder can be read-only, for example after a global install by
// root. Then the binary goes to a cache folder of the user.
function cacheDir() {
  const base =
    process.env.XDG_CACHE_HOME ||
    (process.platform === 'win32' && process.env.LOCALAPPDATA) ||
    (process.platform === 'darwin' ? path.join(os.homedir(), 'Library', 'Caches') : path.join(os.homedir(), '.cache'));
  return path.join(base, 'ldcli-npm', pkg.version);
}

function candidateDirs() {
  return [path.join(__dirname, 'bin'), cacheDir()];
}

function findBinary() {
  for (const dir of candidateDirs()) {
    const file = path.join(dir, exeName());
    if (fs.existsSync(file)) {
      return file;
    }
  }
  return null;
}

async function fetchBuffer(url) {
  if (typeof fetch !== 'function') {
    throw new Error('ldcli needs Node.js 18 or later to download its binary.');
  }
  const res = await fetch(url, { redirect: 'follow' });
  if (!res.ok) {
    throw new Error(`cannot download ${url}: HTTP ${res.status}`);
  }
  return Buffer.from(await res.arrayBuffer());
}

// readTarFile returns the contents of the file called name in a tar archive.
function readTarFile(tar, name) {
  let offset = 0;
  while (offset + 512 <= tar.length) {
    const header = tar.subarray(offset, offset + 512);
    if (header.every((b) => b === 0)) {
      break;
    }
    const field = (start, len) =>
      header
        .subarray(start, start + len)
        .toString('utf8')
        .replace(/\0.*$/s, '');
    const prefix = field(345, 155);
    const entry = (prefix ? prefix + '/' : '') + field(0, 100);
    const size = parseInt(field(124, 12).trim() || '0', 8);
    const type = field(156, 1);
    const body = offset + 512;
    if ((type === '0' || type === '') && path.posix.basename(entry) === name) {
      return tar.subarray(body, body + size);
    }
    offset = body + Math.ceil(size / 512) * 512;
  }
  throw new Error(`the release archive has no file ${name}`);
}

async function download() {
  const archive = `ldcli_${pkg.version}_${target()}.tar.gz`;
  const base = `${RELEASE_URL}/v${pkg.version}`;
  process.stderr.write(`ldcli: downloading ${archive}\n`);

  const [data, sums] = await Promise.all([
    fetchBuffer(`${base}/${archive}`),
    fetchBuffer(`${base}/ldcli_${pkg.version}_checksums.txt`),
  ]);
  const line = sums
    .toString('utf8')
    .split('\n')
    .find((l) => l.trim().endsWith(' ' + archive));
  if (!line) {
    throw new Error(`the checksums file has no entry for ${archive}`);
  }
  const want = line.trim().split(/\s+/)[0];
  const got = crypto.createHash('sha256').update(data).digest('hex');
  if (want !== got) {
    throw new Error(`the checksum of ${archive} is wrong: got ${got}, want ${want}`);
  }

  const binary = readTarFile(zlib.gunzipSync(data), exeName());
  let lastErr;
  for (const dir of candidateDirs()) {
    try {
      fs.mkdirSync(dir, { recursive: true });
      const file = path.join(dir, exeName());
      // Write to a temporary file and rename it, so a second process never runs
      // a part of the file.
      const tmp = `${file}.${process.pid}.tmp`;
      fs.writeFileSync(tmp, binary, { mode: 0o755 });
      fs.renameSync(tmp, file);
      return file;
    } catch (err) {
      lastErr = err;
    }
  }
  throw new Error(`cannot write the ldcli binary: ${lastErr && lastErr.message}`);
}

async function ensureBinary() {
  return findBinary() || download();
}

async function main() {
  let binary;
  try {
    binary = await ensureBinary();
  } catch (err) {
    process.stderr.write(`ldcli: ${err.message}\n`);
    process.exit(1);
  }
  const res = spawnSync(binary, process.argv.slice(2), { stdio: 'inherit' });
  if (res.error) {
    process.stderr.write(`ldcli: cannot run ${binary}: ${res.error.message}\n`);
    process.exit(1);
  }
  if (res.signal) {
    process.kill(process.pid, res.signal);
  }
  process.exit(res.status === null ? 1 : res.status);
}

module.exports = { ensureBinary };

if (require.main === module) {
  main();
}
