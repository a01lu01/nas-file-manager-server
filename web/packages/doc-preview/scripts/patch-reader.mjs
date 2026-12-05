import fs from 'node:fs';
import { createHash } from 'node:crypto';
import { fileURLToPath } from 'node:url';
import { spawnSync } from 'node:child_process';
const root = fileURLToPath(new URL('../', import.meta.url));
const original = fs.readFileSync(root + '../../src/vendor/jsdoc/docToText.cjs', 'utf8');
const hash = s => createHash('sha256').update(s).digest('hex');
if (hash(original) !== '1480cd409c36b0e8890509516ff6909dffd73a825211e821e1e09b880fc635db') throw Error('Upstream hash mismatch');
let source = original;
const replace = (a, b) => { if (source.split(a).length !== 2) throw Error('Patch anchor mismatch: ' + a); source = source.replace(a, b); };
replace('var doc = { html: {}, model: {} };', 'var doc = { model: {} };');
replace('var modelImages = []; try { modelImages = carveImages(cfb) || []; } catch (e) { }', 'var modelImages = []; try { modelImages = carveImages(cfb) || []; } catch (e) { }\n    doc.images = modelImages; // E: one extraction, shared with model references.');
replace('      doc.html[nm] = extractRangeStyled(wd, pieces, a, b, isDeleted, resolve);\n', '');
replace("  docToText.html = function (input) { var doc = parse(input); return doc ? doc.html : null; };", '  // E: HTML generation is deliberately unavailable.');
replace('else if (sc === 0x2417) pp.ttp', 'else if (sc === 0x2416) pp.inTable = !!buf[gp + 2]; // sprmPFInTable\n      else if (sc === 0x6649) pp.tableDepth = dv.getUint32(gp + 2, true); // sprmPItap\n      else if (sc === 0x2417) pp.ttp');
replace('ttp: !!r.ttp, tblw:', 'ttp: !!r.ttp, inTable: !!r.inTable || r.tableDepth > 0, tableDepth: r.tableDepth || 0, tblw:');
replace('if (pp) par.pp = pp;', 'var membership = paraRow && fc != null ? paraRow(fc) : null; if (membership) { par.inTable = membership.inTable; par.tableDepth = membership.tableDepth; } if (pp) par.pp = pp;');
replace("endPara('cell', null);", "endPara('cell', fc);");
replace("        buf = ''; runs = []; curKey = null; curProps = null;   // the terminator paragraph itself is empty", "        if (buf || runs.length) { endPara('cell', fc); lastCellPara = paras[paras.length - 1]; } // E: retain unexpected row-mark text\n        buf = ''; runs = []; curKey = null; curProps = null;");
// Remove the unused HTML formatter entirely; the model still retains all stories.
const from = source.indexOf('  function extractRangeStyled(');
const to = source.indexOf('  function extractRangeModel(', from);
if (from < 0 || to < from) throw Error('HTML function boundaries changed');
source = source.slice(0, from) + source.slice(to);
fs.writeFileSync(root + 'src/vendor/jsdoc/docToText.cjs', source);
const diff = spawnSync('diff', ['-u', '-L', 'a/docToText.cjs', '-L', 'b/docToText.cjs', root + '../../src/vendor/jsdoc/docToText.cjs', root + 'src/vendor/jsdoc/docToText.cjs'], {encoding:'utf8'});
if (diff.status !== 1) throw Error('Cannot generate auditable source diff');
fs.writeFileSync(root + 'provenance/e-reader.patch', diff.stdout);
fs.writeFileSync(root + 'provenance/e-reader.json', JSON.stringify({
  repository: 'https://github.com/Alpaq92/JSDoc', commit: '821695a884e0c0bb8592a635d9524bb3e116cd67', license: '0BSD',
  originalSha256: hash(original), generatedSha256: hash(source), generatorSha256: hash(fs.readFileSync(fileURLToPath(import.meta.url))), patchSha256: hash(diff.stdout),
  changes: ['No HTML API or story HTML generation', 'One image extraction shared with model', 'PAPX table membership/depth', 'Preserve cell paragraph properties and row-mark text'],
}, null, 2) + '\n');
