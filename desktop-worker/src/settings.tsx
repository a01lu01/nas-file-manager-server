import { useState } from "react";
import {
  FolderOpen,
  Link2,
  Moon,
  Palette,
  Play,
  Radio,
  RotateCcw,
  Save,
  ShieldCheck,
  Sliders,
  Square,
  Sun,
} from "lucide-react";
import { parsePairingUri, stamp } from "./model";
import type { T } from "./i18n";
import type { DesktopConfigView, IntakeMode, Locale, SidecarStatus, Theme } from "./types";

const intakeOptions: [IntakeMode, string][] = [
  ["auto", "intakeAuto"],
  ["manual", "intakeManual"],
  ["paused", "intakePaused"],
];

export function SettingsPage({
  cfg,
  apiKeyInput,
  dirty,
  status,
  tab,
  onTab,
  t,
  lang,
  locale,
  setLocale,
  theme,
  setTheme,
  busy,
  onUpdateCfg,
  onApiKeyChange,
  onParsePair,
  onChooseWorkDir,
  onSave,
  onStart,
  onStop,
  onSetIntake,
}: {
  cfg: DesktopConfigView;
  apiKeyInput: string;
  dirty: boolean;
  status: SidecarStatus | null;
  tab: "conn" | "runtime" | "appearance";
  onTab: (next: "conn" | "runtime" | "appearance") => void;
  t: T;
  lang: string;
  locale: Locale;
  setLocale: (l: Locale) => void;
  theme: Theme;
  setTheme: (next: Theme) => void;
  busy: boolean;
  onUpdateCfg: (patch: Partial<DesktopConfigView>) => void;
  onApiKeyChange: (value: string) => void;
  onParsePair: (code: string) => Promise<void>;
  onChooseWorkDir: () => void;
  onSave: () => void;
  onStart: () => void;
  onStop: () => void;
  onSetIntake: (mode: IntakeMode) => void;
}) {
  const [pairInput, setPairInput] = useState("");
  const worker = status?.worker ?? null;
  const running = Boolean(status?.running);
  const currentMode: IntakeMode = worker?.intake.mode ?? "auto";
  const trimmedPair = pairInput.trim();
  const preview = trimmedPair ? parsePairingUri(trimmedPair) : null;

  async function applyPair() {
    if (!trimmedPair) return;
    await onParsePair(trimmedPair);
    setPairInput("");
  }

  return (
    <div className="settings-page">
      <div className="desktop-tabbar">
        <div className="tasks-tabs" role="tablist" aria-label={t("settings")}>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "conn"}
            className={"tasks-tab" + (tab === "conn" ? " active" : "")}
            onClick={() => onTab("conn")}
          >
            <Link2 size={15} aria-hidden="true" />
            <span>{t("tabSettingsConn")}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "runtime"}
            className={"tasks-tab" + (tab === "runtime" ? " active" : "")}
            onClick={() => onTab("runtime")}
          >
            <Sliders size={15} aria-hidden="true" />
            <span>{t("tabSettingsRuntime")}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "appearance"}
            className={"tasks-tab" + (tab === "appearance" ? " active" : "")}
            onClick={() => onTab("appearance")}
          >
            <Palette size={15} aria-hidden="true" />
            <span>{t("tabSettingsAppearance")}</span>
          </button>
        </div>
      </div>

      {tab === "conn" && (
        <>
          <section className="settings-card">
            <div className="settings-card-header">
              <div className="settings-card-title">
                <Radio size={18} aria-hidden="true" />
                <div>
                  <h3>{t("localIntake")}</h3>
                  <p className="settings-card-desc">
                    {!running
                      ? t("intakeStartHint")
                      : t(
                          currentMode === "paused"
                            ? "pausedHint"
                            : currentMode === "manual"
                              ? "manualHint"
                              : "automaticHint"
                        )}
                  </p>
                </div>
              </div>
              <div className="intake-segment" role="radiogroup" aria-label={t("intakeMode")} aria-busy={busy}>
                {intakeOptions.map(([key, label]) => {
                  const active = running && currentMode === key;
                  const tone = active && key === "paused" ? " is-paused" : active ? " is-active" : "";
                  return (
                    <button
                      key={key}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      disabled={!running || busy}
                      className={"intake-segment-btn" + tone}
                      onClick={() => onSetIntake(key)}
                    >
                      {t(label)}
                    </button>
                  );
                })}
              </div>
            </div>
            {running && worker && (
              <div className="settings-card-body">
                <div className="settings-info-strip">
                  <span className="settings-info-label">{t("dispatchMode")}</span>
                  <span className="settings-info-value">
                    {t(worker.intake.protocol === "managed" ? "managedMode" : "observeMode")}
                  </span>
                  <span className="settings-info-label">{t("lastReport")}</span>
                  <span className="settings-info-value">{stamp(worker.intake.lastReport, lang)}</span>
                  {!!worker.intake.interval && (
                    <span className="settings-info-value">
                      {t("beatPeriod", { seconds: String(worker.intake.interval) })}
                    </span>
                  )}
                </div>
              </div>
            )}
          </section>

          <section className="settings-card">
            <div className="settings-card-header">
              <div className="settings-card-title">
                <Link2 size={18} aria-hidden="true" />
                <div>
                  <h3>{t("pairTitle")}</h3>
                  <p className="settings-card-desc">{t("pairDesc")}</p>
                </div>
              </div>
              <span className={"task-chip " + (cfg.has_api_key ? "is-ok" : "")}>
                {cfg.has_api_key ? t("dashKeychainTag") : t("unpaired")}
              </span>
            </div>
            <div className="settings-card-body desktop-stack">
              <label className="settings-field">
                <span className="pair-label">{t("pairCodeLabel")}</span>
                <div className="desktop-inline-row">
                  <textarea
                    className="pair-code-input"
                    rows={2}
                    value={pairInput}
                    autoComplete="off"
                    spellCheck={false}
                    placeholder="nfm-worker://pair?v=1&data=..."
                    onChange={(e) => setPairInput(e.target.value)}
                  />
                  <button type="button" className="button" disabled={busy || !trimmedPair} onClick={applyPair}>
                    {t("pairApply")}
                  </button>
                </div>
              </label>
              {preview?.ok && (
                <div className="pair-preview" role="status">
                  <div className="pair-preview-head">
                    <ShieldCheck size={15} aria-hidden="true" />
                    <strong>{t("pairPreviewTitle")}</strong>
                    <span className="task-chip is-ok">{t("pairKeyIncluded")}</span>
                  </div>
                  <dl className="pair-preview-grid">
                    <div>
                      <dt>{t("pairServerURL")}</dt>
                      <dd>
                        <code>{preview.preview.url}</code>
                      </dd>
                    </div>
                    {preview.preview.label && (
                      <div>
                        <dt>{t("pairNodeLabel")}</dt>
                        <dd>{preview.preview.label}</dd>
                      </div>
                    )}
                  </dl>
                </div>
              )}
              <div className="settings-grid-two">
                <label className="settings-field">
                  <span>{t("pairServerURL")}</span>
                  <input
                    type="url"
                    value={cfg.server_url}
                    placeholder="https://nas.example.com:5301/nfm-dev/"
                    onChange={(e) => onUpdateCfg({ server_url: e.target.value })}
                  />
                </label>
                <label className="settings-field">
                  <span>{t("pairApiKey")}</span>
                  <input
                    type="password"
                    autoComplete="new-password"
                    placeholder={cfg.has_api_key ? t("apiKeySaved") : t("apiKeyPlaceholder")}
                    value={apiKeyInput}
                    onChange={(e) => onApiKeyChange(e.target.value)}
                  />
                </label>
              </div>
              <div className="pair-actions">
                <button type="button" className="primary" disabled={busy} onClick={onSave}>
                  <Save size={14} aria-hidden="true" />
                  {t("saveConfig")}
                </button>
              </div>
            </div>
          </section>
        </>
      )}

      {tab === "runtime" && (
        <section className="settings-card">
          <div className="settings-card-header">
            <div className="settings-card-title">
              <Sliders size={18} aria-hidden="true" />
              <h3>{t("runtimeConfigTitle")}</h3>
            </div>
            {dirty && <span className="task-chip is-warn">{t("unsavedHint")}</span>}
          </div>
          <div className="settings-card-body desktop-stack">
            <label className="settings-field">
              <span>{t("workDir")}</span>
              <div className="desktop-inline-row">
                <input type="text" readOnly value={cfg.work_dir || t("workDirDefault")} />
                <button type="button" className="button" disabled={busy} onClick={onChooseWorkDir}>
                  <FolderOpen size={14} aria-hidden="true" />
                  {t("chooseFolder")}
                </button>
                <button
                  type="button"
                  className="button"
                  disabled={busy || !cfg.work_dir}
                  onClick={() => onUpdateCfg({ work_dir: "" })}
                >
                  <RotateCcw size={14} aria-hidden="true" />
                  {t("resetDefault")}
                </button>
              </div>
            </label>
            <div className="settings-grid-two">
              <label className="settings-field">
                <span>{t("threads")}</span>
                <input
                  type="number"
                  min={0}
                  max={64}
                  value={cfg.threads}
                  onChange={(e) => onUpdateCfg({ threads: Number(e.target.value) })}
                />
              </label>
              <label className="settings-field">
                <span>{t("quotaGib")}</span>
                <input
                  type="number"
                  min={8}
                  max={4096}
                  value={cfg.quota_gib}
                  onChange={(e) => onUpdateCfg({ quota_gib: Number(e.target.value) })}
                />
              </label>
            </div>
            <div className="desktop-settings-footer">
              <label className="desktop-check-row">
                <input
                  type="checkbox"
                  checked={cfg.auto_start}
                  onChange={(e) => onUpdateCfg({ auto_start: e.target.checked })}
                />
                <span>{t("autoStart")}</span>
              </label>
              <div className="pair-header-actions">
                <button type="button" className="button" disabled={busy} onClick={onSave}>
                  <Save size={14} aria-hidden="true" />
                  {t("saveConfig")}
                </button>
                {!running ? (
                  <button type="button" className="primary" disabled={busy} onClick={onStart}>
                    <Play size={14} aria-hidden="true" />
                    {t("startWorker")}
                  </button>
                ) : (
                  <button type="button" className="button desktop-danger-btn" disabled={busy} onClick={onStop}>
                    <Square size={13} aria-hidden="true" />
                    {t("stopWorker")}
                  </button>
                )}
              </div>
            </div>
          </div>
        </section>
      )}

      {tab === "appearance" && (
        <section className="settings-card">
          <div className="settings-card-header">
            <div className="settings-card-title">
              <Palette size={18} aria-hidden="true" />
              <div>
                <h3>{t("appearanceTitle")}</h3>
                <p className="settings-card-desc">{t("appearanceDesc")}</p>
              </div>
            </div>
          </div>
          <div className="settings-card-body">
            <div className="settings-grid-two">
              <label className="settings-field">
                <span>{t("language")}</span>
                <select value={locale} onChange={(e) => setLocale(e.target.value as Locale)}>
                  <option value="zh-CN">简体中文</option>
                  <option value="zh-TW">繁體中文</option>
                  <option value="en">English</option>
                </select>
              </label>
              <div className="settings-field">
                <span>{t("themeLabel")}</span>
                <div className="intake-segment" role="radiogroup" aria-label={t("themeLabel")}>
                  <button
                    type="button"
                    role="radio"
                    aria-checked={theme === "light"}
                    className={"intake-segment-btn desktop-theme-opt" + (theme === "light" ? " is-active" : "")}
                    onClick={() => setTheme("light")}
                  >
                    <Sun size={14} aria-hidden="true" />
                    <span>{t("themeLight")}</span>
                  </button>
                  <button
                    type="button"
                    role="radio"
                    aria-checked={theme === "dark"}
                    className={"intake-segment-btn desktop-theme-opt" + (theme === "dark" ? " is-active" : "")}
                    onClick={() => setTheme("dark")}
                  >
                    <Moon size={14} aria-hidden="true" />
                    <span>{t("themeDark")}</span>
                  </button>
                </div>
              </div>
            </div>
          </div>
        </section>
      )}
    </div>
  );
}
