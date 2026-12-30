import { createHash } from 'node:crypto';
import { readFile, readdir, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const web = fileURLToPath(new URL('../', import.meta.url));
const output = path.resolve(web, '../internal/webui/dist');
const inputs = {};
async function collect(directory) {
  for (const entry of await readdir(directory, { withFileTypes: true })) {
    const file = path.join(directory, entry.name);
    if (entry.isDirectory()) await collect(file);
    else inputs[path.relative(web, file)] = createHash('sha256').update(await readFile(file)).digest('hex');
  }
}
await collect(path.join(web, 'src'));
await collect(path.join(web, 'scripts'));
const docPreview = path.join(web, 'packages/doc-preview');
for (const directory of ['src', 'scripts', 'provenance']) await collect(path.join(docPreview, directory));
for (const name of ['package.json', 'tsconfig.json', 'LICENSE-jsdoc']) {
  const file = path.join(docPreview, name);
  inputs[path.relative(web, file)] = createHash('sha256').update(await readFile(file)).digest('hex');
}
for (const name of ['package.json', 'package-lock.json', 'index.html', 'office-preview.html', 'tsconfig.json', 'vite.config.ts']) inputs[name] = createHash('sha256').update(await readFile(path.join(web, name))).digest('hex');
const lock = JSON.parse(await readFile(path.join(web, 'package-lock.json'), 'utf8'));
const notices = [];
for (const [location, item] of Object.entries(lock.packages)) {
  if (!location || item.dev) continue;
  const directory = path.join(web, location);
  const entries = await readdir(directory, { withFileTypes: true });
  const names = entries.filter(entry => entry.isFile() && /^(license|copying|notice)/i.test(entry.name)).map(entry => entry.name);
  if (!names.length && location === 'node_modules/isarray' && item.version === '1.0.0') {
    const readme = await readFile(path.join(directory, 'README.md'), 'utf8');
    const license = readme.slice(readme.indexOf('## License'));
    if (!license.includes('Copyright (c) 2013 Julian Gruber') || !license.includes('Permission is hereby granted')) {
      throw new Error('The published isarray README no longer includes its MIT license');
    }
    notices.push(`${location} ${item.version}\n\n${license}`);
    continue;
  }
  if (!names.length) throw new Error(`Missing runtime license for ${location}`);
  for (const name of names) notices.push(`${location} ${item.version}\n\n${await readFile(path.join(directory, name), 'utf8')}`);
}
await writeFile(path.join(output, 'THIRD-PARTY-NOTICES.txt'), notices.join('\n\n----------\n\n'));
await writeFile(path.join(output, 'build-sources.json'), `${JSON.stringify({ inputs }, null, 2)}\n`);
