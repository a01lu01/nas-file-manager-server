package server

import "net/http"

type playerText struct {
	Play, Pause, Speed, Volume, Seek, Zoom, Fullscreen, Continuous, Mute string
}

func playerLabels(lang string) playerText {
	switch lang {
	case "zh-CN":
		return playerText{"播放", "暂停", "倍速", "音量", "播放进度", "缩放", "全屏", "连续播放", "静音"}
	case "zh-HK":
		return playerText{"播放", "暫停", "倍速", "音量", "播放進度", "縮放", "全螢幕", "連續播放", "靜音"}
	default:
		return playerText{"Play", "Pause", "Speed", "Volume", "Playback position", "Zoom", "Full screen", "Play continuously", "Mute"}
	}
}

const playbackControlsHTML = `
<div class="playback-controls" hidden role="group">
<div class="playback-actions">
<button type="button" class="media-icon" data-play="{{.Player.Play}}" data-pause="{{.Player.Pause}}" aria-label="{{.Player.Play}}">
<svg class="icon-play" aria-hidden="true" viewBox="0 0 24 24"><path fill="currentColor" d="M7 4l14 8-14 8z"/></svg>
<svg class="icon-pause" aria-hidden="true" viewBox="0 0 24 24"><path d="M8 5v14m8-14v14"/></svg></button>
<span data-time>0:00 / 0:00</span>
<details class="playback-volume"><summary class="media-icon" aria-label="{{.Player.Volume}}"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M4 9v6h4l5 4V5L8 9H4zm12 0a4 4 0 0 1 0 6m2-8a7 7 0 0 1 0 10"/></svg></summary>
<div class="volume-popover"><button class="media-icon" type="button" data-mute aria-label="{{.Player.Mute}}" aria-pressed="false"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M4 9v6h4l5 4V5L8 9H4zm12 2l4 4m0-4l-4 4"/></svg></button>
<input data-volume type="range" aria-label="{{.Player.Volume}}" min="0" max="1" step="0.05" value="1"></div></details>
<select data-rate aria-label="{{.Player.Speed}}">
<option value="0.5">0.5×</option><option value="0.75">0.75×</option><option value="1" selected>1×</option><option value="1.25">1.25×</option><option value="1.5">1.5×</option><option value="1.75">1.75×</option><option value="2">2×</option>
</select>
<button type="button" class="media-icon" data-zoom aria-label="{{.Player.Zoom}}">1×</button>
<button type="button" class="media-icon" data-fullscreen aria-label="{{.Player.Fullscreen}}"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M9 4H4v5m11-5h5v5M4 15v5h5m11-5v5h-5"/></svg></button>
</div>
<input data-seek type="range" aria-label="{{.Player.Seek}}" min="0" step="0.1" value="0">
</div>`

// A failed Range after a publication switch triggers a request for the same
// stable share's current playback URL. At most one recovery runs per version.
const playbackControlsJS = `(() => {
  const video = document.querySelector("video[data-nfm-player]");
  const panel = document.querySelector(".playback-controls");
  if (!video || !panel) return;
  const toggle = panel.querySelector("[data-play]");
  const shell = panel.parentElement;
  const native = new URLSearchParams(location.search).get("controls") === "native";
  const seek = panel.querySelector("[data-seek]");
  const time = panel.querySelector("[data-time]");
  const rate = panel.querySelector("[data-rate]");
  const volume = panel.querySelector("[data-volume]");
  const mute = panel.querySelector("[data-mute]");
  const menu = panel.querySelector(".playback-volume");
  const zoom = panel.querySelector("[data-zoom]");
  const fullscreen = panel.querySelector("[data-fullscreen]");
  const next = document.querySelector("[data-next-video]");
  const continuous = document.querySelector("[data-continuous]");
  const resumeKey = video.dataset.resume ? "nfm-share-progress-v1:" + video.dataset.resume : "";
  let lastSaved = 0, scale = 1, origin, hold, savedRate, hideTimer;
  function reveal() {
    if (native) return;
    clearTimeout(hideTimer);
    panel.classList.remove("controls-idle");
    if (!video.paused && !menu.open && !panel.contains(document.activeElement)) {
      hideTimer = setTimeout(() => panel.classList.add("controls-idle"), 2200);
    }
  }
  function seconds(value) {
    value = Number.isFinite(value) ? Math.max(0, Math.floor(value)) : 0;
    const minutes = Math.floor(value / 60), remainder = String(value % 60).padStart(2, "0");
    return minutes + ":" + remainder;
  }
  function render() {
    toggle.setAttribute("aria-label", video.paused ? toggle.dataset.play : toggle.dataset.pause);
    toggle.classList.toggle("playing", !video.paused);
    mute.setAttribute("aria-pressed", String(video.muted));
    seek.disabled = !Number.isFinite(video.duration);
    if (!seek.disabled) {
      seek.max = String(video.duration);
      seek.value = String(video.currentTime);
    }
    time.textContent = seconds(video.currentTime) + " / " + seconds(video.duration);
  }
  function save(force) {
    if (!resumeKey || !Number.isFinite(video.duration) || !force && Date.now() - lastSaved < 5000) return;
    lastSaved = Date.now();
    try {
      if (video.ended || video.currentTime >= video.duration - 2) localStorage.removeItem(resumeKey);
      else if (video.currentTime > 0) localStorage.setItem(resumeKey, String(video.currentTime));
    } catch {}
  }
  function restore() {
    if (!resumeKey || video.currentTime > 0) return;
    try {
      const stored = Number(localStorage.getItem(resumeKey));
      if (stored > 0 && stored < video.duration - 2) video.currentTime = stored;
    } catch {}
  }
  function release() {
    clearTimeout(hold);
    origin = undefined;
    if (savedRate !== undefined) {
      video.playbackRate = savedRate;
      savedRate = undefined;
    }
  }
  toggle.addEventListener("click", () => {
    if (video.paused) video.play().catch(() => {});
    else video.pause();
  });
  seek.addEventListener("input", () => { video.currentTime = Number(seek.value); });
  rate.addEventListener("change", () => {
    release();
    video.playbackRate = Number(rate.value);
  });
  volume.addEventListener("input", () => {
    video.volume = Number(volume.value);
    video.muted = video.volume === 0;
    render();
  });
  mute.addEventListener("click", () => { video.muted = !video.muted; render(); });
  function expandPage(open) {
    shell.classList.toggle("playback-window", open);
    document.documentElement.classList.toggle("playback-expanded", open);
    fullscreen.setAttribute("aria-pressed", String(open));
    reveal();
  }
  fullscreen.addEventListener("click", async () => {
    if (shell.classList.contains("playback-window")) { expandPage(false); return; }
    try {
      if (document.fullscreenElement) { await document.exitFullscreen(); return; }
      if (document.fullscreenEnabled && shell.requestFullscreen) { await shell.requestFullscreen(); return; }
      if (video.webkitEnterFullscreen) { video.webkitEnterFullscreen(); return; }
    } catch {}
    expandPage(true);
  });
  document.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    if (menu.open) { menu.open = false; menu.querySelector("summary").focus(); }
    else if (shell.classList.contains("playback-window")) expandPage(false);
  });
  zoom.addEventListener("click", () => {
    scale = scale === 1 ? 1.5 : scale === 1.5 ? 2 : 1;
    video.style.transform = "scale(" + scale + ")";
    zoom.textContent = String(scale) + "×";
  });
  video.addEventListener("pointerdown", event => {
    if (native || event.button !== 0 || video.paused) return;
    release();
    origin = [event.clientX, event.clientY, event.pointerId];
    hold = setTimeout(() => {
      savedRate = video.playbackRate;
      video.playbackRate = 2;
    }, 420);
  });
  video.addEventListener("pointermove", event => {
    if (origin && origin[2] === event.pointerId &&
      Math.hypot(event.clientX - origin[0], event.clientY - origin[1]) > 12) release();
  });
  for (const event of ["pointerup", "pointercancel", "pointerleave", "pause", "emptied"]) video.addEventListener(event, release);
  window.addEventListener("blur", release);
  for (const event of ["play", "pause", "loadedmetadata", "timeupdate", "ended"]) video.addEventListener(event, render);
  video.addEventListener("loadedmetadata", restore);
  video.addEventListener("timeupdate", () => save(false));
  video.addEventListener("pause", () => save(true));
  window.addEventListener("pagehide", () => { release(); save(true); });
  if (continuous) {
    try { continuous.checked = localStorage.getItem("nfm-share-continuous") === "1"; } catch {}
    continuous.addEventListener("change", () => {
      try { localStorage.setItem("nfm-share-continuous", continuous.checked ? "1" : "0"); } catch {}
    });
  }
  video.addEventListener("ended", () => {
    save(true);
    if (next && continuous && continuous.checked) {
      const url = new URL(next.href);
      if (url.origin === location.origin) {
        url.searchParams.set("autoplay", "1");
        location.assign(url.href);
      }
    }
  });
  if (!native) {
    video.controls = false;
    panel.hidden = false;
    for (const event of ["pointermove", "pointerdown", "focusin", "focusout"]) shell.addEventListener(event, reveal);
    for (const event of ["play", "pause", "ended"]) video.addEventListener(event, reveal);
    menu.addEventListener("toggle", reveal);
    document.addEventListener("fullscreenchange", () => {
      fullscreen.setAttribute("aria-pressed", String(document.fullscreenElement === shell));
      reveal();
    });
  }
  render();
  if (video.readyState > 0) restore();
  if (new URLSearchParams(location.search).get("autoplay") === "1" && continuous && continuous.checked) video.play().catch(() => {});
})();
`

const sharePlayerJS = `(() => {
  const player = document.querySelector("video[data-publication]");
  if (!player) return;
  let attempted = "";
  player.addEventListener("error", async () => {
    const previous = player.dataset.publication;
    if (!previous || attempted === previous) return;
    attempted = previous;
    const position = player.currentTime;
    const resume = !player.paused;
    try {
      const response = await fetch(location.href, {method:"HEAD", cache:"no-store", referrerPolicy:"no-referrer"});
      const publication = response.headers.get("X-NFM-Publication");
      const path = response.headers.get("X-NFM-Playback");
      if (!response.ok || !publication || previous === publication || !path) return;
      const source = new URL(path, location.href);
      if (source.origin !== location.origin || player.dataset.publication !== previous) return;
      player.dataset.publication = publication;
      player.addEventListener("loadedmetadata", () => {
        if (Number.isFinite(player.duration) && position > 0) player.currentTime = Math.min(position, player.duration);
        if (resume) player.play().catch(() => {});
      }, {once:true});
      player.src = source.href;
      const download = document.querySelector("[data-playback-download]");
      if (download) {
        const allowed = response.headers.get("X-NFM-Download");
        download.hidden = !allowed;
        if (allowed) {
          const url = new URL(allowed, location.href);
          if (url.origin === location.origin) download.href = url.href;
        }
      }
      const filename = response.headers.get("X-NFM-Filename");
      if (filename) {
        const name = decodeURIComponent(filename);
        document.title = name;
        const heading = document.querySelector("main h1");
        if (heading) heading.textContent = name;
        player.setAttribute("aria-label", name);
      }
    } catch {
      // The player continues to display its normal error when unavailable.
    }
  });
})();`

func serveSharePlayer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(sharePlayerJS + "\n" + playbackControlsJS))
	}
}
