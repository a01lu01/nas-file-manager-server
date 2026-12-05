(() => {
  const video = document.querySelector('video[data-watch]');
  if (!video || !video.dataset.watch) return;
  const url = new URL(video.dataset.watch, location.href);
  if (url.origin !== location.origin) return;
  let last, active = 0, sent = 0, sequence = 0, inFlight = false;
  const intervals = [];

  function sample() {
    const next = { wall: performance.now(), media: video.currentTime * 1000 };
    const previous = last;
    last = video.paused || video.seeking || video.readyState < 2 || document.hidden ? undefined : next;
    if (!previous || !last) return;
    const elapsed = next.wall - previous.wall;
    const progression = next.media - previous.media;
    const rate = video.playbackRate;
    if (elapsed <= 0 || elapsed > 2000 || progression <= 0 || rate <= 0 || progression > rate * (elapsed + 200)) return;
    active += Math.min(elapsed, progression / rate);
    let from = Math.round(previous.media), to = Math.round(next.media);
    if (from >= to) return;
    let index = 0;
    while (index < intervals.length && intervals[index].to_ms < from) index++;
    const start = index;
    while (index < intervals.length && intervals[index].from_ms <= to) {
      from = Math.min(from, intervals[index].from_ms);
      to = Math.max(to, intervals[index++].to_ms);
    }
    if (index > start || intervals.length < 128) intervals.splice(start, index - start, { from_ms: from, to_ms: to });
  }

  function flush(urgent = false) {
    const duration = Math.round(video.duration * 1000);
    const value = Math.floor(active);
    if ((!urgent && inFlight) || !Number.isFinite(duration) || duration <= 0 || value <= sent || value < 200 || !intervals.length) return;
    const current = ++sequence;
    const body = JSON.stringify({ sequence: current, duration_ms: duration, active_ms: value,
      intervals: intervals.map(({from_ms, to_ms}) => ({ from_ms, to_ms: Math.min(duration, to_ms) })).filter(part => part.to_ms > part.from_ms) });
    inFlight = true;
    fetch(url, { method: 'POST', body, headers: { 'Content-Type': 'application/json' }, credentials: 'same-origin', keepalive: true })
      .then(result => { if (result.ok) sent = Math.max(sent, value); })
      .catch(() => {})
      .finally(() => { if (sequence === current) inFlight = false; });
  }

  video.addEventListener('timeupdate', sample);
  video.addEventListener('playing', sample);
  for (const event of ['pause', 'waiting', 'seeking', 'ratechange', 'ended']) {
    video.addEventListener(event, () => { last = undefined; if (event === 'pause' || event === 'ended') flush(); });
  }
  document.addEventListener('visibilitychange', () => { last = undefined; if (document.hidden) flush(true); });
  const timer = setInterval(flush, 15000);
  addEventListener('pagehide', event => { last = undefined; flush(true); if (!event.persisted) clearInterval(timer); });
})();
