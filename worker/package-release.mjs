// Run from the repository root on the native runner for each target.
import { releaseKey } from "./update-key.mjs";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFileSync, createReadStream, mkdirSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { isIPv4 } from "node:net";
import { dirname, join, resolve } from "node:path";

const [action, platform, output, installers] = process.argv.slice(2);
const suffix = { "darwin-arm64": ".dmg", "windows-amd64": ".exe", "linux-amd64": ".tar.gz" }[platform];
const binary = resolve(output);
const channel = process.env.NFM_CHANNEL === "internal-preview" ? "internal" : process.env.NFM_CHANNEL;
const [os, arch] = platform.split("-");
assert(suffix && (channel === "internal" || channel === "release"), "Unknown target or channel");
assert.equal(process.platform, os === "windows" ? "win32" : os);
assert.equal(process.arch, arch === "amd64" ? "x64" : arch);
const site = process.env.NFM_UPDATE_SITE || "";
const ip = process.env.NFM_UPDATE_LAN || "";
const flags = ["-s", "-w", "-X", "main.updateChannel=" + channel];
if (channel === "internal") {
  assert(/^https:\/\/[a-z0-9.-]+(:\d+)?\/([a-zA-Z0-9_-]+\/)+$/.test(site), "Provide an HTTPS directory");
  const url = new URL(site);
  assert(url.hostname !== "nfm.skyloong.cc" && url.port !== "0");
  assert(isIPv4(ip) && /^(10\.|172\.(1[6-9]|2\d|3[01])\.|192\.168\.)/.test(ip), "Expected a private IPv4 address");
  flags.push("-X", "main.updateSite=" + site, "-X", "main.updateLAN=" + ip);
} else {
  assert(!site && !ip, "Do not pass LAN settings to a release build");
  flags.push("-X", "main.releasePublicKey=" + releaseKey());
}

if (action === "build") {
  mkdirSync(dirname(binary), { recursive: true });
  execFileSync("go", ["build", "-trimpath", "-buildvcs=false", "-ldflags", flags.join(" "), "-o", binary, "."], {
    cwd: "worker", stdio: "inherit", env: { ...process.env, CGO_ENABLED: "0", GOOS: os, GOARCH: arch },
  });
} else {
  assert.equal(action, "collect");
}

// Read back the packaged helper instead of guessing the build from a Git tag.
const info = JSON.parse(execFileSync(binary, ["version"], { encoding: "utf8" }));
const { version, minimumVersion, build, notes } = JSON.parse(readFileSync("worker/release-notes.json", "utf8"));
assert.deepEqual(info, { version, build: String(build), channel });
if (channel === "release") {
  const trust = JSON.parse(execFileSync(binary, ["update-trust"], { encoding: "utf8" }));
  assert.deepEqual(trust, { publicKey: releaseKey(), feed: "https://nfm.skyloong.cc/updates/media-worker/", channel });
}
assert.equal(version, JSON.parse(readFileSync("desktop-worker/src-tauri/tauri.conf.json", "utf8")).version);
assert(Number.isSafeInteger(build) && build > 0 && build < 1e9);
const rank = (v) => {
  assert(/^(0|[1-9]\d{0,5})(\.(0|[1-9]\d{0,5})){2}$/.test(v));
  return v.split(".").reduce((n, part) => n * 1000000n + BigInt(part), 0n);
};
assert(rank(version) >= rank(minimumVersion));
for (const key of ["zh-CN", "zh-HK", "en"]) {
  const text = notes[key];
  assert(text.trim() && Buffer.byteLength(text) <= 4096 && !/[<>\0]/.test(text));
}
console.log(platform, info);

async function digest(path) {
  const hash = createHash("sha256");
  for await (const bytes of createReadStream(path)) hash.update(bytes);
  return hash.digest("hex");
}

if (action === "collect") {
  const sources = readdirSync(installers).filter((name) => name.endsWith(suffix));
  assert.equal(sources.length, 1, "Expected exactly one installer");
  const out = "dist-artifacts";
  mkdirSync(out);
  const file = ["NFM-Media-Worker", version, "b" + build, platform].join("-") + suffix;
  const target = join(out, file);
  copyFileSync(join(installers, sources[0]), target);
  const sizeBytes = statSync(target).size;
  assert(sizeBytes > 0 && sizeBytes <= 2 ** 30);
  const sha256 = await digest(target);
  const release = { channel, platform, version, build, minimumVersion, notes, file, sizeBytes, sha256 };
  if (channel === "release") release.signingKey = releaseKey();
  release.install = {file,sizeBytes,sha256};
  if(os === "windows") {
    // Leave the per-user NSIS installer, its registry entries and uninstaller alone.
    const zip = file.slice(0,-4)+".zip";
    const archive = join(out,zip);
    execFileSync("python", ["worker/package-windows-update.py",archive,binary]);
    release.install = {file:zip,sizeBytes:statSync(archive).size,sha256:await digest(archive)};
  }
  const raw = JSON.stringify(release, null, 2) + "\n";
  assert(Buffer.byteLength(raw) <= 32 * 1024);
  writeFileSync(join(out, "latest.json"), raw);
  if (os !== "linux") copyFileSync("desktop-worker/THIRD_PARTY_LICENSES.md", join(out, "THIRD_PARTY_LICENSES.md"));
  const lines = [];
  for (const name of readdirSync(out).sort()) {
    lines.push((name === file ? sha256 : await digest(join(out, name))) + "  " + name);
  }
  writeFileSync(join(out, "SHA256SUMS.txt"), lines.join("\n") + "\n");
  console.log(lines.join("\n"));
}
