import { Lifetime } from './lifecycle';
import type { Translate } from './messages';
export const element = <K extends keyof HTMLElementTagNameMap>(tag: K, text?: string): HTMLElementTagNameMap[K] => {
  const node = document.createElement(tag); if (text != null) node.textContent = text; return node;
};
export function button(label: string, action: () => void, life: Lifetime): HTMLButtonElement {
  const node = element('button',label); node.type = 'button'; life.listen(node,'click',action); return node;
}
export function openImage(shell: HTMLElement, url: string, alt: string, origin: HTMLElement, t: Translate, parent: Lifetime, onClose?: () => void): () => void {
  const life = new Lifetime(), dialog = element('div'), toolbar = element('div'), stage = element('div'), image = element('img');
  dialog.className = 'nfm-doc-image-viewer'; dialog.setAttribute('role','dialog'); dialog.setAttribute('aria-modal','true'); dialog.setAttribute('aria-label',t('viewer')); dialog.tabIndex = -1;
  toolbar.className = 'nfm-doc-tools'; stage.className = 'nfm-doc-image-stage'; stage.tabIndex = 0; stage.setAttribute('aria-label',t('pan'));
  image.alt = alt; image.draggable = false;
  let scale = 1, x = 0, y = 0, fitMode = true, drag: {id: number; x: number; y: number} | undefined;
  const paint = () => {
    const maxX = Math.max(0,(image.naturalWidth * scale-stage.clientWidth)/2), maxY = Math.max(0,(image.naturalHeight * scale-stage.clientHeight)/2);
    x = Math.max(-maxX,Math.min(maxX,x)); y = Math.max(-maxY,Math.min(maxY,y));
    image.style.width = `${image.naturalWidth}px`; image.style.height = `${image.naturalHeight}px`;
    image.style.transform = `translate(calc(-50% + ${x}px),calc(-50% + ${y}px)) scale(${scale})`;
  };
  const fit = () => { fitMode = true; x = y = 0; scale = Math.min(1,stage.clientWidth/(image.naturalWidth||1),stage.clientHeight/(image.naturalHeight||1)); paint(); };
  const zoom = (value: number) => { fitMode = false; scale = Math.max(.02,Math.min(8,value)); paint(); };
  const close = () => { life.dispose(); if (!parent.signal.aborted && origin.isConnected) origin.focus(); };
  const closeButton = button(t('close'),close,life);
  toolbar.append(button(t('fitImage'),fit,life),button(t('originalImage'),() => { x=y=0; zoom(1); },life),button(t('zoomOut'),() => zoom(scale/1.25),life),button(t('zoomIn'),() => zoom(scale*1.25),life),closeButton);
  stage.append(image); dialog.append(toolbar,stage);
  const siblings = Array.from(shell.children).filter((n): n is HTMLElement => n instanceof HTMLElement);
  const previous = siblings.map(n => n.inert); siblings.forEach(n => {n.inert=true;});
  life.add(() => { siblings.forEach((n,i) => {n.inert=previous[i];}); dialog.remove(); });
  life.add(() => onClose?.());
  const parentAbort = () => life.dispose(); parent.signal.addEventListener('abort',parentAbort,{once:true});
  life.add(() => parent.signal.removeEventListener('abort',parentAbort));
  life.listen(image,'load',fit); life.listen(image,'error',() => { stage.replaceChildren(element('p',t('imageFailed'))); });
  life.listen(dialog,'keydown',((event: KeyboardEvent) => {
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); }
    else if (event.key === 'Tab') {
      const nodes = [...toolbar.querySelectorAll('button'),stage]; const index = nodes.indexOf(document.activeElement as HTMLButtonElement);
      event.preventDefault(); nodes[(index+(event.shiftKey ? nodes.length-1 : 1))%nodes.length].focus();
    } else if (event.key.startsWith('Arrow')) {
      event.preventDefault(); x += event.key==='ArrowLeft' ? 40 : event.key==='ArrowRight' ? -40 : 0; y += event.key==='ArrowUp' ? 40 : event.key==='ArrowDown' ? -40 : 0; paint();
    }
  }) as EventListener);
  life.listen(stage,'pointerdown',((e: PointerEvent) => { if (!e.isPrimary || e.button !== 0) return; drag={id:e.pointerId,x:e.clientX,y:e.clientY}; stage.setPointerCapture(e.pointerId); }) as EventListener);
  life.listen(stage,'pointermove',((e: PointerEvent) => { if (!drag || e.pointerId!==drag.id) return; x+=e.clientX-drag.x; y+=e.clientY-drag.y; drag.x=e.clientX; drag.y=e.clientY; paint(); }) as EventListener);
  for (const type of ['pointerup','pointercancel','lostpointercapture']) life.listen(stage,type,() => {drag=undefined;});
  const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(() => {if(fitMode) fit(); else paint();}) : undefined;
  observer?.observe(stage); life.add(() => observer?.disconnect());
  shell.append(dialog); image.src=url; closeButton.focus();
  return close;
}
