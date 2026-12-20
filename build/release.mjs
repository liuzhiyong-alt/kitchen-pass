// 原生发布构建与静态 Feed 生成，共用版本、资产名称及大小校验规则。
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFileSync, createReadStream, mkdirSync, mkdtempSync, symlinkSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const root = resolve(fileURLToPath(new URL('..', import.meta.url)));
const maxSize = 512 * 1024 * 1024;
const requiredAssets = ['kitchen-pass-darwin-arm64.dmg', 'kitchen-pass-darwin-arm64.zip', 'kitchen-pass-windows-amd64.exe'];
const assetPattern = /^kitchen-pass-(darwin-(arm64|amd64)\.(zip|dmg)|windows-(arm64|amd64)\.exe)$/;

// normalizeVersion 拒绝非正式标签和潜在路径/命令字符。
export function normalizeVersion(version) {
  if (!/^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/.test(version) || version.length > 64) {
    throw new Error('版本必须为正式 SemVer，例如 v0.2.0');
  }
  return version.replace(/^v/, '');
}

// run 执行参数化本地命令，不通过 shell 解析。
function run(program, args, options = {}) {
  const result = spawnSync(program, args, { cwd: root, stdio: 'inherit', ...options });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${program} 失败 (${result.status})`);
}

// buildDiskImage 将已签名的应用和 Applications 快捷方式放入只读压缩镜像。
function buildDiskImage(dist, bundle, arch) {
  // 隔离镜像内容，避免把 ZIP、其他平台产物和本地数据一起打包。
  const stage = mkdtempSync(join(dist, 'dmg-'));
  const image = join(dist, `kitchen-pass-darwin-${arch}.dmg`);
  try {
    run('ditto', [bundle, join(stage, 'Kitchen Pass.app')]);
    symlinkSync('/Applications', join(stage, 'Applications'));
    run('hdiutil', ['create', '-ov', '-volname', 'Kitchen Pass', '-fs', 'HFS+',
      '-format', 'UDZO', '-srcfolder', stage, image]);
    run('hdiutil', ['verify', image]);
  } finally {
    rmSync(stage, { recursive: true, force: true });
  }
}

// build 构建原生桌面可执行文件；macOS 需原生 SDK 并生成签名 Bundle。
function build(platform, arch, rawVersion) {
  const version = normalizeVersion(rawVersion);
  if (!['amd64', 'arm64'].includes(arch) || !['darwin', 'windows'].includes(platform)) throw new Error('不支持的构建目标');
  if (platform === 'darwin' && process.platform !== 'darwin') throw new Error('macOS 桌面应用必须在 macOS 构建');
  const dist = join(root, 'dist');
  mkdirSync(dist, { recursive: true });
  const ldflags = `-s -w -X main.version=${version}${platform === 'windows' ? ' -H windowsgui' : ''}`;
  const env = { ...process.env, GOOS: platform, GOARCH: arch, CGO_ENABLED: platform === 'darwin' ? '1' : '0' };
  if (platform === 'windows') {
    run('go', ['build', '-trimpath', '-tags', 'production', '-ldflags', ldflags, '-o', join(dist, `kitchen-pass-windows-${arch}.exe`), '.'], { env });
    return;
  }
  const bundle = join(dist, 'Kitchen Pass.app');
  const exe = join(bundle, 'Contents', 'MacOS', 'kitchen-pass');
  const archive = join(dist, `kitchen-pass-darwin-${arch}.zip`);
  // 仅清理本次构建的 dist 产物，不触及已安装应用。
  rmSync(bundle, { recursive: true, force: true });
  mkdirSync(join(bundle, 'Contents', 'MacOS'), { recursive: true });
  // 图标必须在签名前放入资源目录，由签名覆盖。
  const resources = join(bundle, 'Contents', 'Resources');
  mkdirSync(resources, { recursive: true });
  copyFileSync(join(root, 'build/darwin/KitchenPass.icns'), join(resources, 'KitchenPass.icns'));
  writeFileSync(join(bundle, 'Contents', 'Info.plist'), readFileSync(join(root, 'build/darwin/Info.plist'), 'utf8').replaceAll('@VERSION@', version));
  run('go', ['build', '-trimpath', '-tags', 'production', '-ldflags', ldflags, '-o', exe, '.'], { env });
  run('codesign', ['--force', '--sign', '-', bundle]);
  run('codesign', ['--verify', '--strict', bundle]);
  rmSync(archive, { force: true });
  run('/usr/bin/zip', ['-q', '-r', archive, 'Kitchen Pass.app'], { cwd: dist });
  buildDiskImage(dist, bundle, arch);
}

// sha256 流式计算文件哈希，不把完整二进制读入内存。
async function sha256(path) {
  const hash = createHash('sha256');
  for await (const chunk of createReadStream(path)) hash.update(chunk);
  return hash.digest('hex');
}

// generateFeed 只收集约定名称的资产，生成适配更新器的 latest.json 与 checksums.txt。
export async function generateFeed(dir, rawVersion, repo, notes = '') {
  const version = normalizeVersion(rawVersion);
  if (!/^[a-zA-Z0-9_.-]+\/[a-zA-Z0-9_.-]+$/.test(repo)) throw new Error('仓库名格式非法');
  const entries = readdirSync(dir, { withFileTypes: true });
  const names = entries.filter(entry => entry.isFile() && assetPattern.test(entry.name)).map(entry => entry.name).sort();
  if (!requiredAssets.every(name => names.includes(name))) throw new Error('缺少必需发布资产');
  const base = `https://github.com/${repo}/releases`;
  const feed = { version, notes, url: `${base}/tag/v${version}`, assets: {} };
  const checksums = [];
  for (const name of names) {
    const path = join(dir, name);
    const size = statSync(path).size;
    if (size <= 0 || size > maxSize) throw new Error(`资产大小非法: ${name}`);
    const digest = await sha256(path);
    // DMG 只用于手动安装，更新器继续读取 ZIP。
    if (!name.endsWith('.dmg')) feed.assets[name] = { url: `${base}/download/v${version}/${name}`, size, sha256: digest };
    checksums.push(`${digest}  ${name}`);
  }
  writeFileSync(join(dir, 'latest.json'), JSON.stringify(feed, null, 2) + '\n');
  writeFileSync(join(dir, 'checksums.txt'), checksums.join('\n') + '\n');
  return feed;
}

// CLI 仅用于本地构建和生成发布文件，本身不上传资产。
async function main() {
  const [command, ...args] = process.argv.slice(2);
  if (command === 'build') return build(...args);
  if (command === 'feed') {
    const [dir, version, repo, notesPath] = args;
    return generateFeed(resolve(dir), version, repo, notesPath ? readFileSync(notesPath, 'utf8') : '');
  }
  throw new Error('用法: release.mjs build <darwin|windows> <amd64|arm64> <version> | feed <dir> <version> <owner/repo> [notes]');
}

if (process.argv[1] && pathToFileURL(resolve(process.argv[1])).href === import.meta.url) {
  main().catch(error => { console.error(error.message); process.exitCode = 1; });
}
