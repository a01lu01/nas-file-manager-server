package server

import "net/http"

type playerText struct {
	Play, Pause, Speed, Volume, Seek, Zoom, Fullscreen, Continuous string
}

func playerLabels(lang string) playerText {
	switch lang {
	case "zh-CN":
		return playerText{"播放", "暂停", "倍速", "音量", "播放进度", "缩放", "全屏", "连续播放"}
	case "zh-HK":
		return playerText{"播放", "暫停", "倍速", "音量", "播放進度", "縮放", "全螢幕", "連續播放"}
	default:
		return playerText{"Play", "Pause", "Speed", "Volume", "Playback position", "Zoom", "Full screen", "Play continuously"}
	}
}

const playbackControlsHTML = `
<div class="playback-controls" hidden>
<div class="playback-actions">
<button type="button" class="share-button" data-play="{{.Player.Play}}" data-pause="{{.Player.Pause}}">{{.Player.Play}}</button>
<span data-time>0:00 / 0:00</span>
<input data-volume type="range" aria-label="{{.Player.Volume}}" min="0" max="1" step="0.05" value="1">
<select data-rate aria-label="{{.Player.Speed}}">
<option value="0.5">0.5×</option><option value="0.75">0.75×</option><option value="1" selected>1×</option><option value="1.25">1.25×</option><option value="1.5">1.5×</option><option value="1.75">1.75×</option><option value="2">2×</option>
</select>
<button type="button" class="share-button" data-zoom aria-label="{{.Player.Zoom}}">1×</button>
<button type="button" class="share-button" data-fullscreen>{{.Player.Fullscreen}}</button>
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
  const seek = panel.querySelector("[data-seek]");
  const time = panel.querySelector("[data-time]");
  const rate = panel.querySelector("[data-rate]");
  const volume = panel.querySelector("[data-volume]");
  const zoom = panel.querySelector("[data-zoom]");
  const fullscreen = panel.querySelector("[data-fullscreen]");
  const next = document.querySelector("[data-next-video]");
  const continuous = document.querySelector("[data-continuous]");
  const resumeKey = video.dataset.resume ? "nfm-share-progress-v1:" + video.dataset.resume : "";
  let lastSaved = 0, scale = 1, origin, hold, savedRate;
  function seconds(value) {
    value = Number.isFinite(value) ? Math.max(0, Math.floor(value)) : 0;
    const minutes = Math.floor(value / 60), remainder = String(value % 60).padStart(2, "0");
    return minutes + ":" + remainder;
  }
  function render() {
    toggle.textContent = video.paused ? toggle.dataset.play : toggle.dataset.pause;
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
  });
  fullscreen.addEventListener("click", async () => {
    try {
      if (document.fullscreenElement) await document.exitFullscreen();
      else if (panel.parentElement.requestFullscreen) await panel.parentElement.requestFullscreen();
      else if (video.webkitEnterFullscreen) video.webkitEnterFullscreen();
    } catch {}
  });
  zoom.addEventListener("click", () => {
    scale = scale === 1 ? 1.5 : scale === 1.5 ? 2 : 1;
    video.style.transform = "scale(" + scale + ")";
    zoom.textContent = String(scale) + "×";
  });
  video.addEventListener("pointerdown", event => {
    if (event.button !== 0 || video.paused) return;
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
  video.controls = false;
  panel.hidden = false;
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
