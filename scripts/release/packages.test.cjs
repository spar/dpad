const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { parseSums, formula, scoop, pkgbuild, srcinfo, wingetManifests, publishWinget } = require('./packages.cjs');

const names = ['darwin-amd64.tar.gz', 'darwin-arm64.tar.gz', 'linux-amd64.tar.gz',
  'linux-arm64.tar.gz', 'windows-amd64.zip', 'windows-arm64.zip'].map(n => 'dpad-' + n);
const hash = i => String(i).repeat(64);
const sums = parseSums(names.map((n, i) => `${hash(i)}  ${n}`).join('\n') + '\n');
const url = name => 'https://github.com/spar/dpad/releases/download/v1.2.3/' + name;

test('parses sha256sum output', () => {
  assert.equal(Object.keys(sums).length, 6);
  assert.equal(sums['dpad-windows-arm64.zip'], hash(5));
  assert.deepEqual(parseSums(`${hash(7)} *dpad-x.zip\nnot a sum\n`), { 'dpad-x.zip': hash(7) });
});

test('renders a Homebrew formula with a URL and checksum per platform', () => {
  const rb = formula('v1.2.3', sums);
  assert.match(rb, /^ {2}version "1\.2\.3"$/m);
  for (const [i, name] of names.slice(0, 4).entries()) {
    assert.ok(rb.includes(`url "${url(name)}"\n      sha256 "${hash(i)}"`), name);
  }
  assert.match(rb, /on_macos do\n {4}on_arm do\n {6}url "[^"]+darwin-arm64/);
  assert.match(rb, /bin\.install_symlink "dpad" => "dp"/);
});

test('renders a Scoop manifest for both Windows architectures', () => {
  const m = JSON.parse(scoop('v1.2.3', sums));
  assert.equal(m.version, '1.2.3');
  assert.deepEqual(m.architecture['64bit'], { url: url('dpad-windows-amd64.zip'), hash: hash(4) });
  assert.deepEqual(m.architecture.arm64, { url: url('dpad-windows-arm64.zip'), hash: hash(5) });
  assert.deepEqual(m.bin, ['dpad.exe', ['dpad.exe', 'dp']]);
});

test('renders matching PKGBUILD and .SRCINFO for the AUR', () => {
  const pkg = pkgbuild('v1.2.3', sums);
  const info = srcinfo('v1.2.3', sums);
  assert.match(pkg, /^pkgver=1\.2\.3$/m);
  assert.ok(pkg.includes(`source_x86_64=("dpad-1.2.3-x86_64.tar.gz::${url('dpad-linux-amd64.tar.gz')}")`));
  assert.ok(pkg.includes(`sha256sums_aarch64=('${hash(3)}')`));
  assert.ok(info.includes(`\tsource_aarch64 = dpad-1.2.3-aarch64.tar.gz::${url('dpad-linux-arm64.tar.gz')}`));
  assert.ok(info.includes(`\tsha256sums_x86_64 = ${hash(2)}`));
});

test('renders winget manifests for the community repository', () => {
  const { dir, files } = wingetManifests('v1.2.3', sums);
  assert.equal(dir, 'manifests/s/spar/dpad/1.2.3');
  assert.deepEqual(Object.keys(files).sort(),
    ['spar.dpad.installer.yaml', 'spar.dpad.locale.en-US.yaml', 'spar.dpad.yaml']);
  for (const [name, text] of Object.entries(files)) {
    assert.match(text, /^PackageIdentifier: spar\.dpad\nPackageVersion: 1\.2\.3\n/m, name);
    assert.match(text, /\nManifestVersion: 1\.28\.0\n$/, name);
  }
  const installer = files['spar.dpad.installer.yaml'];
  assert.ok(installer.includes(`- Architecture: x64\n  InstallerUrl: ${url('dpad-windows-amd64.zip')}\n  InstallerSha256: ${hash(4)}\n`));
  assert.ok(installer.includes(`- Architecture: arm64\n  InstallerUrl: ${url('dpad-windows-arm64.zip')}\n  InstallerSha256: ${hash(5)}\n`));
  assert.match(installer, /RelativeFilePath: dpad\.exe\n {2}PortableCommandAlias: dp\n/);
});

test('rejects missing assets and odd tags', () => {
  const { 'dpad-linux-arm64.tar.gz': _, ...partial } = sums;
  assert.throws(() => formula('v1.2.3', partial), /dpad-linux-arm64\.tar\.gz/);
  assert.throws(() => scoop('main', sums), /unexpected release tag/);
});

function writeSums() {
  const sumsFile = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'dpad-')), 'SHA256SUMS');
  fs.writeFileSync(sumsFile, names.map((n, i) => `${hash(i)}  ${n}`).join('\n') + '\n');
  return sumsFile;
}

test('skips a winget release while an earlier submission is still open', async () => {
  const sumsFile = writeSums();
  const queries = [];
  const created = [];
  const notFound = () => Promise.reject(Object.assign(new Error('Not Found'), { status: 404 }));
  const github = {
    rest: {
      repos: { getContent: notFound },
      search: { issuesAndPullRequests: async ({ q }) => {
        queries.push(q);
        return { data: { items: [{ html_url: 'https://github.com/microsoft/winget-pkgs/pull/1' }] } };
      } },
      pulls: { create: async (args) => { created.push(args); } },
    },
  };
  const info = [];
  await publishWinget({ github, core: { info: (m) => info.push(m) }, tag: 'v1.2.3', sumsFile, fork: 'spar' });
  assert.deepEqual(queries, ['repo:microsoft/winget-pkgs is:pr is:open author:spar "spar.dpad" in:title']);
  assert.equal(created.length, 0);
  assert.match(info[0], /pull\/1$/);
});

test('cuts the winget branch from the fork, which can be behind upstream', async () => {
  const masters = { spar: 'fork-sha', microsoft: 'upstream-sha' };
  const calls = {};
  const record = (name, data) => async (args) => { calls[name] = args; return { data }; };
  const github = {
    rest: {
      repos: { getContent: async ({ path }) => {
        if (path === 'manifests/s/spar/dpad') return { data: [] };
        throw Object.assign(new Error('Not Found'), { status: 404 });
      } },
      search: { issuesAndPullRequests: async () => ({ data: { items: [] } }) },
      git: {
        getRef: async ({ owner }) => ({ data: { object: { sha: masters[owner] } } }),
        createTree: record('tree', { sha: 'tree-sha' }),
        createCommit: record('commit', { sha: 'commit-sha' }),
        createRef: record('ref', {}),
      },
      pulls: { create: record('pull', { html_url: 'https://github.com/microsoft/winget-pkgs/pull/2' }) },
    },
  };
  await publishWinget({ github, core: { info: () => {} }, tag: 'v1.2.3', sumsFile: writeSums(), fork: 'spar' });
  assert.equal(calls.tree.base_tree, 'fork-sha');
  assert.deepEqual(calls.commit.parents, ['fork-sha']);
  assert.equal(calls.ref.owner, 'spar');
  assert.equal(calls.ref.sha, 'commit-sha');
  assert.equal(calls.pull.owner, 'microsoft');
  assert.equal(calls.pull.head, 'spar:spar.dpad-1.2.3');
  assert.equal(calls.pull.title, 'New version: spar.dpad version 1.2.3');
});
