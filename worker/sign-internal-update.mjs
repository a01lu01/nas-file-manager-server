// Run on the signing Mac after checking the workflow commit. Never copy the key to CI.
import { createPrivateKey, createPublicKey, createHash, sign, verify } from "node:crypto";
import { readFileSync, statSync, writeFileSync, createReadStream } from "node:fs";
import { join } from "node:path";
import { homedir } from "node:os";
import assert from "node:assert/strict";
const file = join(homedir(), ".config/nfm-media-worker/keys/internal-ed25519.pem");
assert.equal(statSync(file).mode & 0o077, 0);
const key = createPrivateKey(readFileSync(file));
const pub = createPublicKey(key);
assert.equal(pub.export({format:"jwk"}).x, "xfmet2I6izYoSvdX0IMzO_XDc_Hdaioi-bPycGXTjyw");
const expected = JSON.parse(readFileSync(new URL("release-notes.json", import.meta.url)));
const dirs = process.argv.slice(2);
assert(dirs.length);
for (const dir of dirs) {
  const raw = readFileSync(join(dir,"latest.json"));
  const m = JSON.parse(raw);
  assert.equal(m.channel,"internal");
  for (const k of Object.keys(expected)) assert.deepEqual(m[k],expected[k]);
  const suffix = {"windows-amd64":".exe","darwin-arm64":".dmg","linux-amd64":".tar.gz"}[m.platform];
  assert(suffix);
  const stem = ["NFM-Media-Worker",m.version,"b"+m.build,m.platform].join("-");
  for (const asset of [m,m.install]) {
    assert.equal(asset.file,stem+(asset===m.install && suffix===".exe"?".zip":suffix));
    const name = join(dir,asset.file);
    assert.equal(statSync(name).size,asset.sizeBytes);
    const hash = createHash("sha256");
    for await (const buf of createReadStream(name)) hash.update(buf);
    assert.equal(hash.digest("hex"),asset.sha256);
  }
  const sig = sign(null,raw,key);
  assert(verify(null,raw,pub,sig));
  writeFileSync(join(dir,"latest.json.sig"),sig);
  const sums=join(dir,"SHA256SUMS.txt");
  const lines=readFileSync(sums,"utf8").split("\n").filter(l=>l && !l.endsWith("  latest.json.sig"));
  lines.push(createHash("sha256").update(sig).digest("hex")+"  latest.json.sig");
  writeFileSync(sums,lines.join("\n")+"\n");
  console.log("verified and signed",m.platform,m.version,m.build);
}
