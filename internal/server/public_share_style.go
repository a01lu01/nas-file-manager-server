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

.playback-shell { width:100%; }
.playback-stage { overflow:hidden; border-radius:8px 8px 0 0; background:#16161c; }
.playback-stage video { display:block; width:100%; transform-origin:center; }
.playback-controls[hidden] { display:none; }
.playback-controls { padding:8px 10px; background:var(--surface,#fff); border:1px solid var(--line,#ddd); border-radius:0 0 8px 8px; }
.playback-actions { display:flex; align-items:center; gap:8px; flex-wrap:wrap; }
.playback-actions [data-volume] { width:100px; }
.playback-actions [data-time] { min-width:70px; font-variant-numeric:tabular-nums; font-size:.9em; }
.playback-controls [data-seek] { margin-top:8px; width:100%; }
.playback-controls select { min-height:32px; }
.page-image { display:block; width:100%; max-height:82vh; object-fit:contain; border-radius:8px; }
@media(max-width:480px) { .playback-actions { gap:4px; } .playback-actions [data-volume] { width:64px; } }
`
