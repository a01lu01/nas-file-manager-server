import { isTauri } from "@tauri-apps/api/core";
import { currentMonitor, getCurrentWindow, LogicalSize, PhysicalPosition } from "@tauri-apps/api/window";

type Size = { width: number; height: number };
type Remembered = Size & { maximized: boolean };
const key = "nfm.desktop.window.v1";

export function fitSize(size: Size, available: Size) {
  const clamp = (v: number, min: number, max: number) =>
    Math.floor(Math.min(max, Math.max(min, Number.isFinite(v) ? v : min)));
  return {width: clamp(size.width,760,available.width), height:clamp(size.height,580,available.height)};
}

function remembered(): Remembered | undefined {
  try {
    const s = JSON.parse(localStorage.getItem(key) || "null");
    if (s && Number.isFinite(s.width) && Number.isFinite(s.height) && typeof s.maximized === "boolean") return s;
  } catch { /* Leave auto fit enabled. */ }
}

// One controller for the main window. Resizing a dashboard card never resizes the window.
export function manageWindow(onFailure: () => void) {
  if (!isTauri()) return () => {};
  const win = getCurrentWindow();
  let disposed = false, applying = false, timer: number | undefined;
  let previous = remembered();
  let last: Remembered | undefined;
  let generation = 0;

  async function measure(): Promise<Remembered> {
    const [size,scale,maximized] = await Promise.all([win.innerSize(),win.scaleFactor(),win.isMaximized()]);
    return {width:Math.round(size.width/scale),height:Math.round(size.height/scale),maximized};
  }
  async function resized(id: number) {
    if (disposed || applying || document.hidden || await win.isMinimized()) return;
    const size = await measure();
    if (disposed || id !== generation || applying || !size.width || !size.height) return;
    if (last && size.width === last.width && size.height === last.height && size.maximized === last.maximized) return;
    previous = size.maximized && last ? {...last,maximized:true} : size;
    if (!size.maximized) last = size;
    localStorage.setItem(key,JSON.stringify(previous));
  }
  const schedule = () => {
    if (applying || disposed) return;
    const id = ++generation;
    window.clearTimeout(timer);
    timer = window.setTimeout(() => void resized(id).catch(onFailure),200);
  };
  const frame = () => new Promise<void>(resolve => requestAnimationFrame(() => resolve()));
  async function apply(reset: boolean) {
    if (applying) return;
    applying = true;
    generation++;
    try {
      await document.fonts.ready;
      await frame();
      if (disposed) return;
      if (reset) {
        localStorage.removeItem(key);
        previous = undefined;
      }
      const monitor = await currentMonitor();
      if (!monitor || disposed) return;
      if (await win.isMaximized()) await win.unmaximize();
      const [outer,inner] = await Promise.all([win.outerSize(),win.innerSize()]);
      const {position,size} = monitor.workArea;
      const scale = monitor.scaleFactor;
      const available = {width:(size.width-outer.width+inner.width)/scale,height:(size.height-outer.height+inner.height)/scale};
      const content = document.querySelector<HTMLElement>(".main-content");
      const target = fitSize(previous ?? {width:Math.max(980,(content?.scrollWidth ?? 0)+184),
        height:Math.max(635,content?.scrollHeight ?? 760)},available);
      if (disposed) return;
      await win.setSize(new LogicalSize(target.width,target.height));
      const [p,frameSize] = await Promise.all([win.outerPosition(),win.outerSize()]);
      const x=Math.max(position.x,Math.min(p.x,position.x+size.width-frameSize.width));
      const y=Math.max(position.y,Math.min(p.y,position.y+size.height-frameSize.height));
      if (x!==p.x || y!==p.y) await win.setPosition(new PhysicalPosition(x,y));
      await frame();
      last=await measure();
      if (previous?.maximized) await win.maximize();
    } finally { applying=false; }
  }
  const fit = () => void apply(true).catch(onFailure);
  window.addEventListener("resize",schedule);
  window.addEventListener("nfm-fit",fit);
  void apply(false).catch(onFailure);
  return () => {
    disposed=true;
    window.clearTimeout(timer);
    window.removeEventListener("resize",schedule);
    window.removeEventListener("nfm-fit",fit);
  };
}
