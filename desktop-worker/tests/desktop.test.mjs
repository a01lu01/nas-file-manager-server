import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { build } from "esbuild";

const bundle = await build({
  stdin: {
    loader: "tsx",
    resolveDir: process.cwd(),
    contents: `
      export * from './src/model'
      export * from './src/i18n'
      import { renderToStaticMarkup } from 'react-dom/server'
      import { Shell } from './src/shell'
      import { Dashboard } from './src/dashboard'
      import { HistoryPage } from './src/history'
      import { HostPage } from './src/host'
      import { SettingsPage } from './src/settings'
      import { translator } from './src/i18n'

      export function renderPage(page, { cfg, status, doctor = null, logs = [], locale = 'zh-CN', theme = 'light', dirty = false, hostTab = 'telemetry', settingsTab = 'conn' }) {
        const t = translator(locale)
        const now = status?.worker?.activity?.now || 1700000000000
        const noop = () => {}
        const asyncNoop = async () => {}
        const body =
          page === 'dashboard' ? (
            <Dashboard cfg={cfg} status={status} now={now} t={t} lang={locale} busy={false} onQuickPair={asyncNoop} openHistory={noop} openHost={noop} openSettings={noop} />
          ) : page === 'history' ? (
            <HistoryPage status={status} logs={logs} now={now} t={t} lang={locale} onClearLogs={noop} />
          ) : page === 'host' ? (
            <HostPage cfg={cfg} status={status} doctor={doctor} tab={hostTab} onTab={noop} t={t} lang={locale} busy={false} onDoctor={noop} />
          ) : (
            <SettingsPage cfg={cfg} apiKeyInput="" dirty={dirty} status={status} tab={settingsTab} onTab={noop} t={t} lang={locale} locale={locale} setLocale={noop} theme={theme} setTheme={noop} busy={false} onUpdateCfg={noop} onApiKeyChange={noop} onParsePair={asyncNoop} onChooseWorkDir={noop} onSave={noop} onStart={noop} onStop={noop} onSetIntake={noop} />
          )
        return renderToStaticMarkup(
          <Shell page={page} go={noop} t={t} lang={locale} serverUrl={cfg.server_url} onOpenConnection={noop} nodeName={status?.worker?.activity?.node || 'office-mac'} version="0.2.7" status={status} running={Boolean(status?.running)} runningCount={status?.worker?.activity?.running?.length || 0} configured={Boolean(cfg.server_url && cfg.has_api_key)} intakeMode={status?.worker?.intake?.mode} lastError={status?.last_error} busy={false} onStart={noop} onStop={noop}>
            {body}
          </Shell>
        )
      }
    `,
  },
  alias: {
    react: process.cwd() + "/node_modules/react",
    "lucide-react": process.cwd() + "/node_modules/lucide-react",
  },
  bundle: true,
  format: "esm",
  platform: "browser",
  jsx: "automatic",
  write: false,
  define: { "process.env.NODE_ENV": '"production"' },
});

const m = await import(
  "data:text/javascript;base64," + Buffer.from(bundle.outputFiles[0].contents).toString("base64")
);

const giB = 1024 ** 3;
const cfg = {
  server_url: "https://nas.example:5301/nfm-dev",
  server_instance: "1".repeat(32),
  node_id: "9".repeat(32),
  node_label: "office-mac",
  work_dir: "",
  threads: 0,
  quota_gib: 64,
  auto_start: false,
  has_api_key: true,
  custom_ffmpeg: "",
  custom_ffprobe: "",
};

const runningStatus = {
  running: true,
  ipc_addr: "127.0.0.1:12345",
  power_state: "normal",
  cooldown_remaining_secs: 0,
  last_error: null,
  worker: {
    version: "0.2.7",
    build: "2",
    intake: { mode: "auto", revision: 3, protocol: "managed", state: "ready", interval: 30, lastReport: 1700000000000 - 2000, rejected: 1 },
    activity: {
      now: 1700000000000,
      node: "office-mac",
      running: [
        {
          key: "run-1",
          id: "abcdef1234567890abcdef1234567890",
          kind: "encoding",
          node: "office-mac",
          started: 1700000000000 - 45000,
          state: "running",
          phase: "encode",
          spent: { source: 8000 },
          done: 42,
          total: 100,
          source: 200 * 1024 * 1024,
          profile: { name: "course-avc", revision: "a".repeat(64) },
          execution: { encode_backend: "cpu" },
        },
      ],
      history: [
        {
          key: "hist-1",
          id: "11223344556677889900aabbccddeeff",
          kind: "encoding",
          node: "office-mac",
          started: 1700000000000 - 300000,
          ended: 1700000000000 - 180000,
          state: "decoded",
          phase: "report",
          spent: { source: 10000, encode: 90000, upload: 12000, readback: 5000, report: 1000 },
          done: 100,
          total: 100,
          source: 200 * 1024 * 1024,
          output: 110 * 1024 * 1024,
          profile: { name: "course-avc", revision: "a".repeat(64) },
          readback: true,
          reusedBytes: 200 * 1024 * 1024,
          execution: { encode_backend: "cpu", encode_fallback: "gpu_busy" },
        },
      ],
      warnings: [],
      used: 18 * giB,
      lastNAS: 1700000000000 - 2000,
    },
    system: {
      sampledAt: 1700000000000,
      cpu: 78.4,
      ram: 16 * giB,
      available: 6 * giB,
      adapters: [{ index: 0, name: "Apple M4", load: 91, used: 4 * giB, total: 16 * giB, encode: 62, decode: 18 }],
    },
    free: 120 * giB,
    quota: 64 * giB,
    threads: 0,
    cpus: "0-9",
    tool: "7.1",
    encoders: ["libx264", "libx265"],
  },
};

test("3-locale words have matching placeholders and all referenced t() keys exist", () => {
  for (const [key, labels] of Object.entries(m.words)) {
    assert.equal(labels.length, 3, key);
    assert.ok(labels.every((x) => x.trim()), key);
    const params = (s) => s.match(/\{\w+\}/g)?.sort() ?? [];
    for (const v of labels) assert.deepEqual(params(v), params(labels[0]), key);
  }
  for (const file of ["App", "shell", "dashboard", "history", "host", "settings"]) {
    const src = readFileSync("src/" + file + ".tsx", "utf8");
    for (const [, key] of src.matchAll(/\bt\("(\w+)"/g)) assert.ok(m.words[key], `${file}: ${key}`);
  }
  assert.equal(m.translator("zh-CN")("history"), "记录");
});

test("all static CSS classes exist across cascaded stylesheets and source has zero inline styles", () => {
  const main = readFileSync("src/main.tsx", "utf8");
  const files = Array.from(main.matchAll(/import\s+["']([^"']+\.css)["']/g), (x) => x[1]);
  assert.equal(files.length, 6);
  const css = files.map((f) => readFileSync("src/" + f, "utf8")).join("\n");
  for (const file of ["App", "shell", "dashboard", "history", "host", "settings"]) {
    const src = readFileSync("src/" + file + ".tsx", "utf8");
    assert.doesNotMatch(src, /style=\{/, `${file}: inline style forbidden`);
    for (const [, names] of src.matchAll(/className="([^"]+)"/g)) {
      for (const name of names.split(/\s+/).filter(Boolean)) {
        assert.match(css, new RegExp("\\." + name + "(?![\\w-])"), `${file}: missing CSS .${name}`);
      }
    }
  }
});

test("4-tier health color tones and pairing URI parser hide raw key", () => {
  assert.equal(m.meterTone(null), "is-empty");
  assert.equal(m.meterTone(40), "");
  assert.equal(m.meterTone(65), "is-mid");
  assert.equal(m.meterTone(78), "is-warn");
  assert.equal(m.meterTone(93), "is-danger");

  const key = "k".repeat(40);
  const uri =
    "nfm-worker://pair?v=1&data=" +
    Buffer.from(JSON.stringify({ url: "https://nas.example/nfm/", instance_id: "1".repeat(32), key, label: "办公室 Mac" })).toString("base64url");
  const parsed = m.parsePairingUri(uri);
  assert.equal(parsed.ok, true);
  assert.equal(parsed.preview.label, "办公室 Mac");
  assert.ok(!JSON.stringify(parsed).includes(key));
  assert.equal(m.parsePairingUri("http://bad").ok, false);
});

test("4 desktop pages render cleanly in running, stopped, and unpaired states across themes", () => {
  const doctor = {
    ok: true,
    binaries: [{ name: "ffmpeg", path: "/app/ffmpeg", exists: true, sha256: "a".repeat(64), expected_sha256: "a".repeat(64), checksum_ok: true, version_line: "7.1" }],
    worker_doctor: null,
    error: null,
  };
  const logs = [{ ts: 1700000000000, stream: "host", line: "started ok" }];

  const dash = m.renderPage("dashboard", { cfg, status: runningStatus, theme: "light" });
  assert.ok(!dash.includes("desktop-topbar") && !dash.includes('class="tasks-hero"'), "dashboard removes top connection card");
  assert.ok(dash.includes("sidebar-conn-wrap") && dash.includes("sidebar-conn-card") && dash.includes("sidebar-conn-popover"));
  assert.ok(dash.includes("连接状态") && dash.includes("上报正常"));
  assert.ok(dash.includes("https://nas.example:5301/nfm-dev") && dash.includes("点击前往「设置 · 接单与连接」"));
  assert.ok(dash.indexOf("硬件状态") < dash.indexOf("任务与接单"));
  assert.equal(dash.match(/dash-card-btn/g)?.length, 2, "hardware and tasks cards are clickable buttons");
  assert.equal(dash.match(/tasks-toolbar-btn/g)?.length, 1, "recent history header bar is a clickable button");
  const statusGridSlice = dash.slice(dash.indexOf('class="dash-status-grid"'), dash.indexOf('aria-label="当前任务"'));
  assert.ok(!statusGridSlice.includes("dash-mini-btn") && !statusGridSlice.includes("调整接单") && !statusGridSlice.includes("查看详情"));
  assert.ok(!dash.includes("本机已领取"), "active tasks omits localOnly subtitle");
  assert.ok(!dash.includes("查看全部"), "recent history omits view-all button");
  const recentBtnIdx = dash.indexOf("tasks-toolbar-btn");
  const recentBtnEndIdx = dash.indexOf("</button>", recentBtnIdx);
  const recentTableIdx = dash.indexOf("<table", recentBtnIdx);
  assert.ok(recentBtnIdx !== -1 && recentTableIdx > recentBtnEndIdx, "table stays outside recent history header button");
  assert.equal(dash.match(/class="dash-meter-track"/g)?.length, 4);
  assert.ok(dash.includes("dash-meter-row dash-meter-inline is-warn"));
  assert.ok(dash.includes("dash-meter-row dash-meter-inline is-danger"));
  assert.ok(!dash.includes("style="));

  const dashUnpaired = m.renderPage("dashboard", {
    cfg: { ...cfg, server_url: "", has_api_key: false },
    status: { running: false, ipc_addr: null, power_state: "normal", cooldown_remaining_secs: 0, last_error: null, worker: null },
  });
  assert.ok(dashUnpaired.includes("配对到 NFM Server") && dashUnpaired.includes("nav-dot is-warn"));
  assert.ok(dashUnpaired.includes("sidebar-conn-card") && dashUnpaired.includes("sidebar-power-btn is-start"));
  assert.ok(!dash.includes('class="language"') && !dash.includes('class="theme-toggle"'), "sidebar omits language and theme controls");
  assert.ok(dash.includes("sidebar-power-btn is-stop"));

  const hist = m.renderPage("history", { cfg, status: runningStatus, logs, theme: "dark" });
  assert.ok(!dash.includes("tasks-hero-refresh") && !hist.includes("tasks-hero-refresh"), "dashboard and history omit refresh button");
  assert.ok(hist.includes("desktop-tabbar") && !hist.includes('class="tasks-hero"'), "history drops gradient hero card");
  assert.ok(hist.includes("desktop-task-id") && hist.includes("11223344") && hist.includes('role="tablist"'));
  assert.ok(!hist.includes("course-avc") && !hist.includes("回退 CPU") && !hist.includes("缓存复用"), "table omits stacked chips");
  assert.ok(hist.includes("节省 45.0%") && !hist.includes("200 MiB → 110 MiB</span>"), "savings column shows compact badge only");
  assert.ok(!hist.includes("task-reason-hint"), "result column shows single status badge only");
  assert.ok(!hist.includes("style="));

  const host = m.renderPage("host", { cfg, status: runningStatus, doctor, theme: "dark", hostTab: "telemetry" });
  assert.ok(!host.includes("tasks-hero-refresh") && !host.includes("执行自检"), "host telemetry omits refresh and topbar doctor button");
  assert.ok(host.includes("desktop-tabbar") && !host.includes('class="settings-hero"'), "host drops gradient hero card");
  assert.equal(host.match(/class="node-ring"/g)?.length, 5);
  assert.ok(host.includes("engine-bars") && host.includes("cap-groups-grid"));
  assert.ok(host.includes("算力与编码") && host.includes("存储与带宽") && host.includes("内存与保护"));
  assert.ok(!host.includes("style="));

  const hostDoctor = m.renderPage("host", { cfg, status: runningStatus, doctor, theme: "dark", hostTab: "doctor" });
  assert.ok(!hostDoctor.includes("tasks-hero-refresh") && hostDoctor.includes("执行自检"), "host doctor tab keeps run doctor button");
  assert.ok(hostDoctor.includes("内置二进制自检") && hostDoctor.includes("doctor-table"));

  const settings = m.renderPage("settings", { cfg, status: runningStatus, theme: "light", dirty: true });
  const settingsRuntime = m.renderPage("settings", { cfg, status: runningStatus, theme: "light", dirty: true, settingsTab: "runtime" });
  assert.ok(!settings.includes("tasks-hero-refresh") && !settings.includes("执行自检") && !settingsRuntime.includes("执行自检"), "settings omits refresh and doctor button");
  assert.ok(settings.includes("desktop-tabbar") && !settings.includes('class="settings-hero"'), "settings drops gradient hero card");
  assert.ok(settings.includes('role="radiogroup"') && settings.includes('role="tablist"'));
  assert.ok(settings.includes("接单与连接") && settings.includes("运行参数") && settings.includes("外观与语言"));
  assert.ok(!settings.includes("page-heading"));
  assert.ok(!settings.includes("style="));
  const stylesCss = readFileSync("src/styles.css", "utf8");
  assert.match(stylesCss, /\.cap-groups-grid\s*\{[^}]*align-items:\s*start/);
  assert.match(stylesCss, /min-width:\s*560px/);
  assert.match(stylesCss, /white-space:\s*nowrap/);
});
