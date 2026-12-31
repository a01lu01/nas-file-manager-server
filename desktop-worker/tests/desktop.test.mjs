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
      export { fitSize } from './src/window-fit'
      export * from './src/runtime-poll'
      export { runtimeEvents } from './src/runtime'
      export * from '../worker/console/src/task-number'
      import { OfferDialog } from './src/intake'
      export { trayWords } from './src/intake'
      export function renderOffer(locale) {
        return renderToStaticMarkup(<OfferDialog t={translator(locale)} offer={{token:"private-key",kind:"verification",processor:"CPU",bytes:4096,expires:Date.now()+10000}} onDesk={()=>{}} busy={false}/>)
      }
      export * from './src/i18n'
      export * from './src/policy-model'
      export { desktopDiagnostic } from './src/settings'
      import { renderToStaticMarkup } from 'react-dom/server'
      import { Shell } from './src/shell'
      import { Dashboard } from './src/dashboard'
      import { UpdateDialog } from './src/updates'
      export function renderUpdate(view, locale, opts={}) {
        return renderToStaticMarkup(<UpdateDialog {...opts} view={view} run={()=>{}} close={()=>{}} locale={locale} t={translator(locale)} />)
      }
      import { HistoryPage } from './src/history'
      import { HostPage } from './src/host'
      import { MaintenanceDialog, SettingsPage } from './src/settings'
      import { defaultDesktopPolicy } from './src/policy-model'
      import { translator } from './src/i18n'

      export function renderMaintenance({ cfg, status, doctor = null, policy = defaultDesktopPolicy(), probes = {}, activeProbe = '', locale = 'zh-CN', busy = false }) {
        const t = translator(locale)
        const noop = () => {}
        return renderToStaticMarkup(
          <MaintenanceDialog cfg={cfg} status={status} doctor={doctor} policy={policy} probes={probes} activeProbe={activeProbe} busy={busy} t={t} onDoctor={noop} onRunProbe={noop} onRunAll={noop} onReset={noop} onClose={noop} />
        )
      }

      export function renderPage(page, { cfg, policy = defaultDesktopPolicy(), status, doctor = null, logs = [], locale = 'zh-CN', theme = 'light', dirty = false, settingsTab = 'connection' }) {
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
            <HostPage cfg={cfg} status={status} t={t} lang={locale} busy={false} onOpenSettings={noop} onOpenMaintenance={noop} />
          ) : (
            <SettingsPage cfg={cfg} policy={policy} apiKeyInput="" dirty={dirty} status={status} doctor={doctor} tab={settingsTab} onTab={noop} t={t} lang={locale} locale={locale} setLocale={noop} theme={theme} setTheme={noop} busy={false} onUpdateCfg={noop} onUpdatePolicy={noop} onApiKeyChange={noop} onParsePair={asyncNoop} onChooseWorkDir={noop} onSave={asyncNoop} onDiscard={noop} onResetDefaults={asyncNoop} onSetIntake={noop} onDoctor={asyncNoop} />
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
  work_dir: "/Users/test/nfm-work",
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
    encoders: ["libx264", "libx265", "h264_videotoolbox"],
    hardware_backends: ["videotoolbox"],
  },
};

test("3-locale words have matching placeholders and all referenced t() keys exist", () => {
  for (const [key, labels] of Object.entries(m.words)) {
    assert.equal(labels.length, 3, key);
    assert.ok(labels.every((x) => x.trim()), key);
    const params = (s) => s.match(/\{\w+\}/g)?.sort() ?? [];
    for (const v of labels) assert.deepEqual(params(v), params(labels[0]), key);
  }
  for (const file of ["App", "shell", "dashboard", "history", "host", "settings", "runtime", "updates"]) {
    const src = readFileSync("src/" + file + ".tsx", "utf8");
    for (const [, key] of src.matchAll(/\bt\("(\w+)"\s*[,)]/g)) assert.ok(m.words[key], `${file}: ${key}`);
  }
  assert.equal(m.translator("zh-CN")("history"), "记录");
});

test("all static CSS classes exist across cascaded stylesheets and source has zero inline styles", () => {
  const main = readFileSync("src/main.tsx", "utf8");
  const files = Array.from(main.matchAll(/import\s+["']([^"']+\.css)["']/g), (x) => x[1]);
  assert.equal(files.length, 6);
  const css = files.map((f) => readFileSync("src/" + f, "utf8")).join("\n");
  for (const file of ["App", "shell", "dashboard", "history", "host", "settings", "runtime", "updates"]) {
    const src = readFileSync("src/" + file + ".tsx", "utf8");
    assert.doesNotMatch(src, /style=\{/, `${file}: inline style forbidden`);
    for (const [, names] of src.matchAll(/className="([^"]+)"/g)) {
      for (const name of names.split(/\s+/).filter(Boolean)) {
        assert.match(css, new RegExp("\\." + name + "(?![\\w-])"), `${file}: missing CSS .${name}`);
      }
    }
  }
});

test("4-tier health color tones, policy helpers and hardware backend detection", () => {
  assert.equal(m.meterTone(null), "is-empty");
  assert.equal(m.meterTone(40), "");
  assert.equal(m.meterTone(65), "is-mid");
  assert.equal(m.meterTone(78), "is-warn");
  assert.equal(m.meterTone(93), "is-danger");

  const jobs = m.updateTaskKinds(["preview"], "automatic_encoding", true);
  assert.deepEqual(jobs, ["assessment", "automatic_encoding", "preview"]);
  assert.deepEqual(m.updateTaskKinds(jobs, "assessment", false), ["preview"]);

  assert.equal(m.cpuBudgetOf(runningStatus.worker), 10);
  assert.deepEqual(m.cpuTierPreset("balanced", 10), { threads: 5, encode_threads: 5, max_load: 75 });
  assert.equal(m.selectedCpuTier(5, 5, 75, 10), "balanced");
  assert.deepEqual(m.detectHardwareBackends(runningStatus.worker), ["videotoolbox"]);
  assert.deepEqual(
    m.detectHardwareBackends({ encoders: ["h264_nvenc", "hevc_qsv", "h264_amf"] }),
    ["nvenc", "qsv", "amf"]
  );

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

test("desktopDiagnostic exports allowlist only with no URL, ID, label or paths", () => {
  const doctor = {
    ok: true,
    binaries: [{ name: "ffmpeg", path: "/secret/path/ffmpeg", exists: true, sha256: "a".repeat(64), expected_sha256: "a".repeat(64), checksum_ok: true, version_line: "7.1" }],
    worker_doctor: null,
    error: null,
  };
  const report = m.desktopDiagnostic(cfg, runningStatus, doctor, m.defaultDesktopPolicy(), { server: { ok: true, detail: "ok" } });
  const serialized = JSON.stringify(report);
  assert.equal(report.app, "desktop-worker");
  assert.equal(report.doctorOk, true);
  assert.equal(report.gpuBackend, "auto");
  assert.equal(report.probes.server, true);
  assert.doesNotMatch(serialized, /nas\.example|office-mac|\/Users\/test|\/secret\/path|111111111111|999999999999/);
});

test("4 desktop pages and 3 settings tabs render cleanly across states and themes", () => {
  const doctor = {
    ok: true,
    binaries: [{ name: "ffmpeg", path: "/app/ffmpeg", exists: true, sha256: "a".repeat(64), expected_sha256: "a".repeat(64), checksum_ok: true, version_line: "7.1" }],
    worker_doctor: null,
    error: null,
  };
  const logs = [{ ts: 1700000000000, stream: "host", line: "started ok" }];

  const dash = m.renderPage("dashboard", { cfg, status: runningStatus, theme: "light" });
  assert.ok(!dash.includes("desktop-topbar") && !dash.includes('class="tasks-hero"'));
  assert.ok(dash.includes("sidebar-conn-wrap") && dash.includes("sidebar-conn-popover"));
  assert.ok(dash.includes("点击前往「设置」") && dash.indexOf("硬件状态") < dash.indexOf("任务与接单"));
  assert.equal(dash.match(/dash-card-btn/g)?.length, 2);
  assert.equal(dash.match(/tasks-toolbar-btn/g)?.length, 1);
  assert.ok(!dash.includes("style="));

  const dashUnpaired = m.renderPage("dashboard", {
    cfg: { ...cfg, server_url: "", has_api_key: false },
    status: { running: false, ipc_addr: null, power_state: "normal", cooldown_remaining_secs: 0, last_error: null, worker: null },
  });
  assert.ok(dashUnpaired.includes("配对到 NFM Server") && dashUnpaired.includes("sidebar-power-btn is-start"));

  const hist = m.renderPage("history", { cfg, status: runningStatus, logs, theme: "dark" });
  assert.ok(hist.includes("desktop-tabbar") && hist.includes("desktop-task-id") && !hist.includes("style="));

  const host = m.renderPage("host", { cfg, status: runningStatus, theme: "dark" });
  assert.ok(host.includes("console-topbar") && host.includes("维护自检") && host.includes("配置本机"));
  assert.equal(host.match(/class="node-ring"/g)?.length, 5);
  assert.ok(!host.includes("环境自检") && !host.includes("style="));

  const sConn = m.renderPage("settings", { cfg, status: runningStatus, doctor, theme: "light", dirty: true, settingsTab: "connection" });
  assert.equal(sConn.match(/class="settings-tab(?: active)?"/g)?.length, 3);
  assert.ok(sConn.includes("desktop-settings-top") && sConn.includes("pair-endpoint") && sConn.includes("intake-meta-grid"));
  assert.ok(sConn.includes("本机接单范围") && sConn.includes("工作时段") && sConn.includes("开机自动启动"));
  assert.ok(sConn.includes("settings-appearance-card") && sConn.includes("settings-save-bar is-dirty") && sConn.includes("放弃修改"));
  assert.ok(sConn.includes("hint-tip") && sConn.includes('role="tooltip"'));
  assert.ok(!sConn.includes("settings-hero") && !sConn.includes("style="));

  const sPerf = m.renderPage("settings", { cfg, status: runningStatus, doctor, theme: "dark", settingsTab: "performance" });
  assert.ok(sPerf.includes("policy-split") && sPerf.includes("节能") && sPerf.includes("均衡") && sPerf.includes("性能"));
  assert.equal(sPerf.match(/<details class="settings-accordion policy-advanced" open=""/g)?.length, 2);
  for (const label of ["Apple VideoToolbox（M 系列 / macOS）", "NVIDIA NVENC", "Intel Quick Sync (QSV)", "AMD AMF", "desktop-hw-strip"]) {
    assert.ok(sPerf.includes(label), label);
  }
  assert.ok(sPerf.includes("自动回退 CPU") && !sPerf.includes("style="));

  const sStorage = m.renderPage("settings", { cfg, status: runningStatus, doctor, theme: "light", settingsTab: "storage" });
  assert.ok(sStorage.includes("policy-split") && sStorage.includes("工作盘与缓存") && sStorage.includes("读取与图片任务"));
  assert.ok(sStorage.includes("policy-inline-card") && sStorage.includes("检查可清理空间") && !sStorage.includes("style="));

  const sUnpaired = m.renderPage("settings", {
    cfg: { ...cfg, server_url: "", has_api_key: false },
    status: { running: false, ipc_addr: null, power_state: "normal", cooldown_remaining_secs: 0, last_error: null, worker: null },
  });
  assert.ok(sUnpaired.includes("pair-card is-unpaired") && sUnpaired.includes("配对到 NFM Server"));

  const maintHtml = m.renderMaintenance({ cfg, status: runningStatus, doctor, locale: "zh-CN" });
  assert.ok(maintHtml.includes("一键自检") && maintHtml.includes("导出诊断报告") && maintHtml.includes("恢复默认运行参数"));
  assert.ok(maintHtml.includes("内置 FFmpeg") && maintHtml.includes("完整性校验通过") && maintHtml.includes("probe-row-actions"));
  assert.ok(!maintHtml.includes("执行自检"));
  assert.ok(maintHtml.includes("hint-tip") && maintHtml.includes("is-down"));
  for (const k of ["Server 连通性", "工作盘读写", "FFmpeg / ffprobe", "编码器列表"]) {
    assert.ok(maintHtml.includes(k), k);
  }
  assert.ok(!maintHtml.includes("style="));

  // #11 兼容非 32 位十六进制的 node_id 标识
  const key = "k".repeat(40);
  const principalUri =
    "nfm-worker://pair?v=1&data=" +
    Buffer.from(
      JSON.stringify({
        url: "https://nas.example/nfm/",
        instance_id: "1".repeat(32),
        node_id: "worker-office-mac.1",
        key,
      })
    ).toString("base64url");
  const parsedPrincipal = m.parsePairingUri(principalUri);
  assert.equal(parsedPrincipal.ok, true);
  assert.equal(parsedPrincipal.preview.nodeId, "worker-office-mac.1");

  // #5 JSON 错误友好化
  const zh = m.translator("zh-CN");
  assert.equal(
    m.formatUiError('{"code":"workspace_busy","status":"stopped"}', zh),
    "节点正在运行中，工作区已锁定"
  );

  // #2 逐字段校验与四档可编辑 CPU 预设
  const badErrs = m.validateDesktopSettings(
    { ...cfg, server_url: "http://insecure.local", threads: 999 },
    { ...m.defaultDesktopPolicy(), gpu_quality: 99 },
    10,
    zh
  );
  assert.ok(badErrs.server_url && badErrs.threads && badErrs.gpu_quality);
  assert.ok(sPerf.includes('aria-label="性能档位"') && !sPerf.includes('disabled="">自定义'));

  // normalizeDesktopPolicy 兼容缺失字段与 cache_hours=0 自动关闭 reuse/auto_clean
  const normalized = m.normalizeDesktopPolicy({ jobs: ["encoding", "invalid_job"], cache_hours: 0, reuse: true, auto_clean: true });
  assert.deepEqual(normalized.jobs, ["encoding"]);
  assert.equal(normalized.reuse, false);
  assert.equal(normalized.auto_clean, false);

  // 运行中策略排空态与异常原因在底部保存栏准确渲染
  const pendingStatus = {
    ...runningStatus,
    worker: {
      ...runningStatus.worker,
      policy: { revision: 2, pending: true, damaged: false, filter: false, reason: "" },
    },
  };
  const pendingHtml = m.renderPage("settings", { cfg, status: pendingStatus, settingsTab: "performance" });
  assert.ok(pendingHtml.includes("等待当前任务结束后生效") && pendingHtml.includes("settings-save-bar is-dirty"));

  const reasonStatus = {
    ...runningStatus,
    worker: {
      ...runningStatus.worker,
      policy: { revision: 3, pending: false, damaged: false, filter: false, reason: "policy_filter" },
    },
  };
  const reasonHtml = m.renderPage("settings", { cfg, status: reasonStatus, settingsTab: "connection" });
  assert.ok(reasonHtml.includes("不支持此任务筛选组合") && reasonHtml.includes("settings-save-bar is-problem"));

  // 总览计数必须统计全量历史而非仅最近 3 条，且优先使用后端 summary。
  const manyHistory = Array.from({ length: 8 }, (_, idx) => ({
    ...runningStatus.worker.activity.history[0],
    key: "att-" + idx,
    id: String(idx).padStart(32, "a"),
    state: "input_failed",
    readback: false,
  }));
  const fullDash = m.renderPage("dashboard", {
    cfg,
    status: {
      ...runningStatus,
      worker: {
        ...runningStatus.worker,
        activity: {
          ...runningStatus.worker.activity,
          running: [],
          history: [runningStatus.worker.activity.history[0], ...manyHistory],
        },
      },
    },
  });
  assert.ok(fullDash.includes('<div class="dash-stat-box is-attention"><span>异常 / 待核查</span><strong>8</strong></div>'));
  assert.ok(fullDash.includes('<div class="dash-stat-box is-done"><span>已完成</span><strong>1</strong></div>'));

  const summaryDash = m.renderPage("dashboard", {
    cfg,
    status: {
      ...runningStatus,
      worker: {
        ...runningStatus.worker,
        activity: {
          ...runningStatus.worker.activity,
          running: [],
          history: [runningStatus.worker.activity.history[0]],
          summary: { total: 12, running: 1, attention: 8, completed: 3 },
        },
      },
    },
  });
  assert.ok(summaryDash.includes('<div class="dash-stat-box is-running"><span>进行中</span><strong>1</strong></div>'));
  assert.ok(summaryDash.includes('<div class="dash-stat-box is-attention"><span>异常 / 待核查</span><strong>8</strong></div>'));
  assert.ok(summaryDash.includes('<div class="dash-stat-box is-done"><span>已完成</span><strong>3</strong></div>'));
});

test("maintenance only shows individual checks until they run", () => {
  for (const locale of ["zh-CN", "zh-TW", "en"]) {
    const t = m.translator(locale);
    const one = { server: { ok: false, detail: "network error" } };
    const render = (probes, activeProbe) => m.renderMaintenance({cfg, status: runningStatus, probes, activeProbe, locale});
    const count = (html) => html.split(">" + t("runProbe") + "</button>").length - 1;
    assert.equal(count(render({})), 4);
    assert.equal(count(render(one, "disk")), 2);
    const ok = { ok: true };
    const done = render({ ...one, disk: ok, tools: ok, encoders: ok });
    assert.equal(count(done), 0);
    assert.ok(done.includes(t("runAllProbes")) && done.includes(t("probeFailed")) && done.includes("network error"));
  }
});

test("Server task labels keep local dates, long ordinals and legacy IDs", () => {
  const row = { id: "abc123456", taskNumber: "M1224001-2026" };
  const t = m.translator("zh-CN");
  assert.equal(m.taskLabel(row,t), "12月24日 任务1");
  assert.equal(m.taskLabel(row,t,true), "12月24日 媒体任务1");
  assert.equal(m.taskLabel({...row,taskNumber:"I01011000-2027"},m.translator("en"),true), "1/1 Index task 1000");
  for (const invalid of [undefined, "M0229001-2026", "M1201000-2026", "bad"]) {
    assert.equal(m.taskLabel({...row,taskNumber:invalid},t), "abc12345");
  }
  for (const q of ["1224001", "m1224001-2026", "12月24日任务1", "媒体任务1", "abc12345"]) {
    assert.equal(m.filterHistory([row],q,"",0,0,t).length,1,q);
  }
});

test("runtime events group repeats, preserve recovery and strip raw details", () => {
  const wait = { stream:"stderr", ts:1, line:JSON.stringify({status:"task_waiting",code:"workspace_quota",task_number:"M1224001-2026",path:"private/token"}) };
  const resumed = { stream:"stderr", ts:3, line:'{"status":"poll_resumed"}' };
  const rows = m.runtimeEvents([wait,{...wait,ts:2},resumed,{...wait,ts:4},{...wait,line:"private/token",ts:5}]);
  assert.deepEqual(rows.map(r => r.tone), ["info","attention","normal","attention"]);
  assert.equal(rows[3].action, "storage");
  assert.equal(rows[3].count, 2);
  assert.equal(rows[3].number, "M1224001-2026");
  assert.equal(rows[3].last, 2);
  assert.ok(!JSON.stringify(rows).includes("private"));
});

test("updates require explicit confirmation of a compatible release and show installation guidance", () => {
  const item = { version: "0.3.0", build: 3, current: "0.3.0", currentBuild:"2", minimumVersion:"0.2.9",
    sizeBytes: 1024, channel: "internal", ticket: "a".repeat(64), file: "example.dmg",
    notes: { "zh-CN":"新版本", "zh-HK":"繁體說明", en:"Release notes" } };
  for (const locale of ["zh-CN","zh-TW","en"]) {
    const t = m.translator(locale);
    const render = (status) => m.renderUpdate({result:{...item, status}},locale);
    const available = render("available");
    assert.ok(available.includes(t("updateDownload")) && available.includes(item.notes[locale==="zh-TW"?"zh-HK":locale]));
    for (const state of ["latest","incompatible","downloaded"]) assert.ok(!render(state).includes(t("updateDownload")));
    const signed = {result:{...item,status:"available",auto:true}};
    assert.ok(!available.includes(t("installNow")));
    assert.ok(m.renderUpdate(signed,locale,{running:true}).includes(t("installNow")));
    assert.ok(m.renderUpdate(signed,locale,{running:true,jobs:true}).includes(t("installLater")));
    const waiting=m.renderUpdate(signed,locale,{running:true,state:{phase:"waiting",percent:100}});
    assert.ok(waiting.includes(t("installCancel")) && !waiting.includes(t("updateDownload")));
    assert.ok(render("downloaded").includes("example.dmg"));
    assert.ok(m.renderUpdate({error:"update_missing"},locale).includes(t("update_missing")));
  }
});

test("startup attempts retain only safe fields and translate the current failure", () => {
  const [row] = m.runtimeEvents([{ts: 1, stream:"host", line:"startup_error attempt=7 pid=217 from=auto reason=start_timeout exit=1 ms=15001 secret=abc"}]);
  assert.equal(row.label, "logStartError");
  assert.match(row.detail, /attempt=7 .*reason=start_timeout/);
  assert.doesNotMatch(row.detail, /abc/);
  for (const locale of m.locales) {
    for (const key of ["start_locked","start_config","start_policy","start_tools","start_read","start_exit","start_timeout","start_pipe","start_spawn","start_storage","worker_exited"]) {
      assert.doesNotMatch(m.formatUiError(key, m.translator(locale)), /^(err_|start_|worker_)/);
    }
  }
});

test("diagnostics separate desktop and worker counters without process identifiers", () => {
  const good = { first: 100, latest: 101, peak: 120, samples: 3, elapsed_seconds: 120 };
  const handles = { desktop: { ...good, pid: 999, command: "/private" }, worker: { ...good, first: "secret" } };
  const report = m.desktopDiagnostic(cfg, { ...runningStatus, handles }, null);
  assert.deepEqual(report.handles, { desktop: good, worker: null });
  assert.equal(m.desktopDiagnostic(cfg, null, null).handles, undefined);
});

test("offline desktop version follows the bundled release and a running worker reports its own build", () => {
  const release = JSON.parse(readFileSync(new URL("../../worker/release-notes.json", import.meta.url), "utf8"));
  const offline = m.desktopDiagnostic(cfg, null, null);
  assert.equal(offline.version, release.version);
  assert.equal(offline.build, String(release.build));
  assert.equal(offline.revision, "");
  const worker = { ...runningStatus.worker, version: "0.3.1", build: "4" };
  const previous = m.desktopDiagnostic(cfg, { ...runningStatus, worker }, null);
  assert.deepEqual([previous.version, previous.build, previous.revision], ["0.3.1", "4", "R1"]);
});

function pollHarness() {
  const calls = [], snapshots = [];
  let timer;
  const clock = {
    setTimeout(cb, ms) {
      assert.equal(ms, 2000);
      assert.equal(timer, undefined);
      timer = cb;
      return 0;
    },
    clearTimeout() { timer = undefined; },
  };
  const poll = m.runtimePoll(
    (known) => new Promise((resolve, reject) => calls.push({ known, resolve, reject })),
    (value) => snapshots.push(value), clock
  );
  const tick = () => { const fn = timer; timer = undefined; return fn?.(); };
  return { calls, snapshots, poll, tick };
}

test("manual refreshes coalesce and cannot restore older logs after clear", async () => {
  const { calls, snapshots, poll, tick } = pollHarness();
  poll.show(true);
  const fresh = poll.refresh();
  assert.equal(poll.refresh(), fresh);
  assert.equal(calls.length, 1);
  calls[0].resolve({ log_revision: 1, logs: ["stale"] });
  await Promise.resolve();
  assert.equal(calls.length, 2);
  assert.equal(calls[1].known, null);
  calls[1].resolve({ log_revision: 2, logs: [] });
  await fresh;
  assert.deepEqual(snapshots, [{ log_revision: 2, logs: [] }]);
  const failed = tick();
  assert.equal(calls[2].known, 2);
  calls[2].reject(new Error("transient"));
  await failed;
  const recovered = tick();
  assert.equal(calls[3].known, 2);
  calls[3].resolve({ log_revision: 2, logs: null });
  await recovered;
  poll.dispose();
  assert.equal(tick(), undefined);
});

test("tray pauses UI only, resuming rereads once and disposal ignores late responses", async () => {
  const { calls, snapshots, poll, tick } = pollHarness();
  poll.show(true);
  poll.show(false);
  await poll.refresh();
  calls[0].resolve({ log_revision: 1 });
  await new Promise(setImmediate);
  assert.deepEqual(snapshots, []);
  assert.equal(tick(), undefined);
  poll.show(true);
  poll.show(true);
  assert.equal(calls.length, 2);
  calls[1].resolve({ log_revision: 2 });
  await new Promise(setImmediate);
  assert.equal(snapshots.length, 1);
  poll.show(false);
  assert.equal(tick(), undefined);
  poll.show(true);
  assert.equal(calls[2].known, 2);
  poll.dispose();
  calls[2].resolve({ log_revision: 3 });
  await new Promise(setImmediate);
  assert.equal(snapshots.length, 1);
  assert.equal(tick(), undefined);
});

test("manually completed history is separate from readback", () => {
  const r = { ...runningStatus.worker.activity.history[0], reviewed: 12, state: "failed", readback: false }
  assert.equal(m.matchesGroup(r,"attention"), false)
  assert.equal(m.matchesGroup(r,"completed"), true)
  assert.equal(m.matchesGroup(r,"checked"), false)
  assert.equal(m.rowState(r),"reviewedLocal")
})

test("window restores logical dimensions within the new display work area", () => {
  const available = {width:1100,height:700}
  assert.deepEqual(m.fitSize({width:1640,height:980},available),available)
  assert.deepEqual(m.fitSize({width:960,height:650},available),{width:960,height:650})
  assert.deepEqual(m.fitSize({width:NaN,height:0},available),{width:760,height:580})
})

test("desktop confirmation, tray and dashboard use the same three locales", () => {
  for (const lang of m.locales) {
    const t = m.translator(lang);
    const labels = m.trayWords(t);
    for (const [key, value] of Object.entries(labels)) assert.notEqual(value, key);
    const html = m.renderOffer(lang);
    assert.ok(html.includes(labels.acceptJob) && html.includes(labels.skipJob) && html.includes(labels.estimateUnknown));
    assert.ok(!html.includes("private-key"));
    const status = structuredClone(runningStatus);
    status.worker.decision = { ask:true, acOnly:true, block:"powerBattery", until:0 };
    const settings = m.renderPage("settings", { cfg, status, locale: lang });
    assert.ok(settings.includes(t("imagesHeld")) && settings.includes(t("batteryYield")));
    assert.ok(m.renderPage("dashboard", { cfg, status, locale:lang }).includes(labels.powerBattery));
  }
});
