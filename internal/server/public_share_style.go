package server

// Used by both public share pages. The receiver can navigate with ordinary
// links and the browser's own video controls.
const publicShareStyles = `
:root {
  color-scheme: light dark;
  font: 16px/1.5 system-ui, sans-serif;
  --page: #f5f6fa;
  --surface: #fff;
  --text: #242c3e;
  --muted: #566079;
  --border: #dce1eb;
  --accent: #3d47a8;
  --highlight: #eceefa;
  color: var(--text);
  background: var(--page);
}
* { box-sizing: border-box; }
body { margin: 0; }
.share-page {
  max-width: 60rem;
  margin: auto;
  padding: 1rem;
  padding: max(1rem, env(safe-area-inset-top)) max(1rem, env(safe-area-inset-right))
           max(1.5rem, env(safe-area-inset-bottom)) max(1rem, env(safe-area-inset-left));
}
.share-page.is-video { max-width: 74rem; }
.office-frame { width: 100%; height: 72dvh; min-height: 22rem; border: 1px solid var(--border); border-radius: .6rem; background: var(--surface); display: block; }
h1 {
  margin: .5rem 0 1rem;
  font-size: clamp(1.25rem, 1rem + 1.2vw, 2rem);
  line-height: 1.25;
  overflow-wrap: anywhere;
}
a { color: var(--accent); touch-action: manipulation; }
a:focus-visible { outline: 2px solid var(--accent); outline-offset: 3px; }
.breadcrumbs ol, .share-items { list-style: none; margin: 0; padding: 0; }
.breadcrumbs ol { display: flex; flex-wrap: wrap; align-items: baseline; gap: .25rem .55rem; }
.breadcrumbs li { min-width: 0; overflow-wrap: anywhere; }
.breadcrumbs li + li::before { content: "›"; color: var(--muted); margin-inline-end: .55rem; }
.breadcrumbs a { display: inline-block; padding-block: .5rem; }
.share-items { display: grid; gap: .5rem; }
.share-item, .share-button {
  min-height: 46px;
  min-width: 0;
  border: 1px solid var(--border);
  border-radius: .65rem;
  background: var(--surface);
}
.share-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: .65rem;
  height: 100%;
  padding: .65rem .85rem;
  text-decoration: none;
  color: var(--text);
}
.share-items li:target .share-item { border-color: var(--accent); background: var(--highlight); }
.item-name { min-width: 0; overflow-wrap: anywhere; }
.item-kind { color: var(--muted); font-size: .8rem; }
.share-buttons { display: flex; flex-wrap: wrap; gap: .5rem; margin-block: .85rem; }
.share-button { display: inline-flex; align-items: center; padding: .55rem .85rem; text-decoration: none; }
.share-message { color: var(--muted); }
video {
  display: block;
  width: 100%;
  height: auto;
  max-height: 74vh;
  max-height: min(80dvh, max(9rem, calc(100dvh - 7.5rem)));
  object-fit: contain;
  background: #111;
  border-radius: .65rem;
}
@media (min-width: 48rem) {
  .share-items { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .share-page {
    padding-left: max(1.5rem, env(safe-area-inset-left));
    padding-right: max(1.5rem, env(safe-area-inset-right));
  }
}
@media (hover: hover) and (pointer: fine) {
  .share-item:hover, .share-button:hover { background: var(--highlight); }
}
@media (prefers-color-scheme: dark) {
  :root {
    --page: #171b27;
    --surface: #212637;
    --text: #edf0fa;
    --muted: #bac3d5;
    --border: #404b63;
    --accent: #c3c7ff;
    --highlight: #30364d;
  }
}


.playback-shell { position:relative; width:100%; background:#101014; border-radius:.8rem; overflow:hidden; }
.playback-stage { overflow:hidden; }
.playback-stage video { transform-origin:center; border-radius:0; }
.playback-controls[hidden], .share-download[hidden] { display:none; }
.playback-controls { position:absolute; inset:auto 0 0; padding:1.25rem .75rem .55rem; color:#fff;
  background:linear-gradient(transparent,rgba(13,13,19,.88) 45%); transition:opacity .18s; }
.playback-controls.controls-idle:not(:focus-within) { opacity:0; pointer-events:none; }
.playback-actions { display:flex; align-items:center; gap:4px; min-width:0; }
.media-icon, .playback-actions select { display:inline-grid; place-items:center; width:36px; height:38px;
  border:0; border-radius:7px; background:none; color:#fff; cursor:pointer; touch-action:manipulation; }
.media-icon svg { width:21px; height:21px; fill:none; stroke:currentColor; stroke-width:1.8; stroke-linecap:round; stroke-linejoin:round; }
.media-icon .icon-pause, .media-icon.playing .icon-play { display:none; }
.media-icon.playing .icon-pause { display:block; }
.media-icon:focus-visible, .playback-actions select:focus-visible, .playback-controls [data-seek]:focus-visible { outline:2px solid #d6d7ff; outline-offset:2px; }
.playback-actions [data-time] { margin-inline-end:auto; white-space:nowrap; font-variant-numeric:tabular-nums; font-size:.79rem; }
.playback-actions select { width:auto; min-width:48px; background:#242633; font-size:.85rem; padding:0 4px; }
.playback-controls [data-seek] { display:block; margin:0; width:100%; height:20px; accent-color:#ccc7ff; cursor:pointer; }
.playback-volume { position:relative; }
.playback-volume summary { list-style:none; }
.playback-volume summary::-webkit-details-marker { display:none; }
.volume-popover { position:absolute; right:0; bottom:100%; display:flex; gap:6px; align-items:center;
  padding:4px 7px; background:#2b2d3b; border-radius:9px; z-index:1; }
.volume-popover [data-volume] { width:96px; accent-color:#ccc7ff; }
.volume-popover [aria-pressed=true] { background:#5e5ca4; }
.playback-shell:fullscreen, .playback-window { width:100%; height:100%; border-radius:0; }
.playback-window { position:fixed; inset:0; z-index:10; }
.playback-expanded { overflow:hidden; }
.playback-shell:fullscreen .playback-stage, .playback-window .playback-stage { height:100%; display:grid; place-items:center; }
.playback-shell:fullscreen video, .playback-window video { max-height:100%; height:100%; }
.playback-shell:fullscreen .playback-controls, .playback-window .playback-controls {
  padding-left:max(.75rem,env(safe-area-inset-left)); padding-right:max(.75rem,env(safe-area-inset-right));
  padding-bottom:max(.65rem,env(safe-area-inset-bottom));
}
.share-download { margin-top:.75rem; }
.page-image { display:block; width:100%; max-height:82vh; object-fit:contain; border-radius:8px; }
@media(max-width:480px) {
  .playback-controls { padding-inline:5px; }
  .playback-actions { gap:2px; }
  .playback-actions .media-icon { width:32px; height:38px; }
}
@media(prefers-reduced-motion:reduce) { .playback-controls { transition:none; } }
`
