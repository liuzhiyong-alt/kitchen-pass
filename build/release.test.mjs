// 测试 Feed 生成器的真实输出，所有发布资产均为临时测试文件。
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { generateFeed, normalizeVersion } from './release.mjs';

// 使用真实文件内容验证哈希、大小、URL 和发布日志。
test('生成包含两个平台资产的版本 Feed 与校验清单', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'kitchen-pass-feed-'));
  try {
    const fixtures = { 'kitchen-pass-windows-amd64.exe': 'windows fixture', 'kitchen-pass-darwin-arm64.zip': 'macOS fixture' };
    for (const [name, bytes] of Object.entries(fixtures)) await writeFile(join(dir, name), bytes);
    // 首装镜像应纳入校验清单，但不能混入自动更新列表。
    const dmg = 'kitchen-pass-darwin-arm64.dmg';
    const image = 'disk image fixture';
    await writeFile(join(dir, dmg), image);
    await writeFile(join(dir, 'unrelated.txt'), 'ignored');
    const feed = await generateFeed(dir, 'v0.2.0', 'example/kitchen-pass', '测试发布日志');
    assert.equal(feed.version, '0.2.0');
    assert.equal(feed.notes, '测试发布日志');
    assert.equal(feed.url, 'https://github.com/example/kitchen-pass/releases/tag/v0.2.0');
    assert.deepEqual(Object.keys(feed.assets), Object.keys(fixtures).sort());
    for (const [name, bytes] of Object.entries(fixtures)) {
      assert.deepEqual(feed.assets[name], {
        url: `https://github.com/example/kitchen-pass/releases/download/v0.2.0/${name}`,
        size: Buffer.byteLength(bytes), sha256: createHash('sha256').update(bytes).digest('hex'),
      });
    }
    assert.deepEqual(JSON.parse(await readFile(join(dir, 'latest.json'), 'utf8')), feed);
    const imageSum = createHash('sha256').update(image).digest('hex');
    const sums = `${imageSum}  ${dmg}\n` + Object.entries(feed.assets).map(([name, asset]) => `${asset.sha256}  ${name}`).join('\n') + '\n';
    assert.equal(await readFile(join(dir, 'checksums.txt'), 'utf8'), sums);
  } finally { await rm(dir, { recursive: true, force: true }); }
});

// 不允许无效 tag 或缺失、空白的必需产物进入发布清单。
test('拒绝无效版本及不完整资产', async () => {
  for (const version of ['dev', 'v1.2', 'v1.0.0-rc.1', '../v1.2.3']) assert.throws(() => normalizeVersion(version));
  const dir = await mkdtemp(join(tmpdir(), 'kitchen-pass-invalid-'));
  try {
    await assert.rejects(generateFeed(dir, 'v1.0.0', 'example/kitchen-pass'), /缺少/);
    await writeFile(join(dir, 'kitchen-pass-windows-amd64.exe'), '');
    await writeFile(join(dir, 'kitchen-pass-darwin-arm64.zip'), 'fixture');
    await assert.rejects(generateFeed(dir, 'v1.0.0', 'example/kitchen-pass'), /缺少/);
    await writeFile(join(dir, 'kitchen-pass-darwin-arm64.dmg'), 'disk image');
    await assert.rejects(generateFeed(dir, 'v1.0.0', 'example/kitchen-pass'), /大小/);
  } finally { await rm(dir, { recursive: true, force: true }); }
});
