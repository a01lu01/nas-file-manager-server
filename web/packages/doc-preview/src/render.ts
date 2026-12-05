import type { DocResult, Paragraph, Run, Notice } from './doc-types';
import { blocks, color, lineHeight, tableScale } from './layout';
import { Lifetime } from './lifecycle';
import { element, openImage } from './image-viewer';
import type { Translate } from './messages';
export type ImageRequest = { url: string; index: number; alt: string; signal: AbortSignal };
export type TableMode = 'original' | 'fit';
export type TableControl = { setTableMode: (mode: TableMode) => void };
export type RenderOptions = { tableMode?: TableMode; tableControls?: boolean; onImage?: (image: ImageRequest) => void; onWarning?: (notice: Notice) => void; onImageLayer?: (close: (() => void) | null) => void; onBatch?: (count: number) => void };

export async function renderDoc(shell: HTMLElement, result: DocResult, t: Translate, life: Lifetime, options: RenderOptions = {}): Promise<TableControl> {
  const tools = element('div'), mode = element('button'), body = element('div');
  let tableMode: TableMode = options.tableMode ?? 'original';
  tools.className='nfm-doc-tools'; body.className='nfm-doc-paper';
  mode.type='button'; tools.append(mode);
  const modeLabel = () => { mode.textContent=t(tableMode==='fit'?'original':'fit'); mode.setAttribute('aria-pressed',String(tableMode==='fit')); mode.setAttribute('aria-label',`${t('tableMode')}: ${t(tableMode)}; ${mode.textContent}`); };
  modeLabel();
  if(options.tableControls!==false) shell.append(tools);
  if(result.warnings.length) {
    const notice=element('div'); notice.className='nfm-doc-notice';
    for(const warning of result.warnings) { notice.append(element('p',t(warning.code,warning.params))); options.onWarning?.(warning); }
    shell.append(notice);
  }
  shell.append(body);
  const urls = new Map<number,string>(), linked = new Set<number>(); let closeImage = () => {};
  life.add(() => {closeImage(); for(const url of urls.values()) URL.revokeObjectURL(url); urls.clear();});
  function image(index: number): HTMLElement {
    const resource=result.images[index]; if(!resource) return element('span',t('imageSkipped'));
    let url=urls.get(index);
    if(!url) { url=URL.createObjectURL(new Blob([resource.bytes.buffer as ArrayBuffer],{type:resource.mime})); urls.set(index,url); }
    const img=element('img'), trigger=element('button'); trigger.type='button'; trigger.className='nfm-doc-image';
    const alt=t('image',{index:index+1}); img.alt=alt; img.loading='lazy'; img.decoding='async'; img.src=url;
    if(resource.width) img.style.width=`${resource.width/20}pt`;
    trigger.append(img); trigger.setAttribute('aria-label',`${t('viewer')}: ${alt}`);
    const ownedUrl=url;
    life.listen(trigger,'click',() => {
      closeImage();
      if(options.onImage) options.onImage({url:ownedUrl,index,alt,signal:life.signal});
      else {
        closeImage=openImage(shell,ownedUrl,alt,trigger,t,life,() => options.onImageLayer?.(null));
        options.onImageLayer?.(closeImage);
      }
    });
    life.listen(img,'error',() => {trigger.replaceChildren(element('span',t('imageFailed'))); trigger.disabled=true;});
    return trigger;
  }
  function run(r: Run): HTMLElement {
    if(r.imageIndex!=null) {linked.add(r.imageIndex); return image(r.imageIndex);}
    const span=element(r.va==='super'?'sup':r.va==='sub'?'sub':'span',r.text ?? (r.reference ? `[${t(r.reference.code)}${r.reference.index ? ' '+r.reference.index : ''}]` : ''));
    if(r.b) span.style.fontWeight='bold'; if(r.i) span.style.fontStyle='italic';
    span.style.textDecorationLine=[r.u?'underline':'',r.strike?'line-through':''].filter(Boolean).join(' ');
    if(r.uStyle) span.style.textDecorationStyle=r.uStyle;
    if(r.spacing!=null) span.style.letterSpacing=`${r.spacing}pt`;
    if(r.highlight!=null) span.style.backgroundColor=color(r.highlight);
    if(r.size) span.style.fontSize=`${r.size}pt`;
    span.style.lineHeight='normal'; // A larger inline font must still expand its line box.
    if(r.font) span.style.fontFamily=`"${r.font}", system-ui, sans-serif`;
    if(r.color!=null) span.style.color=color(r.color);
    return span;
  }
  function* paragraph(parent: HTMLElement,p: Paragraph): Generator<void> {
    const node=element('p'); node.className='nfm-doc-paragraph'; parent.append(node);
    node.style.textAlign=['left','center','right','justify'][p.align] ?? 'left';
    if(p.pp) {
      for(const [key,css] of [['indL','paddingLeft'],['indR','paddingRight'],['ind1','textIndent'],['spB','marginTop'],['spA','marginBottom']] as const) {
        const n=p.pp[key]; if(n!=null) node.style[css]=`${key==='ind1'?n/20:Math.max(0,n/20)}pt`;
      }
      const line=lineHeight(p.pp.line,p.pp.lineMult); if(line) node.style.lineHeight=line;
      if((p.pp.ind1??0)<0) node.style.paddingLeft=`${Math.max(0,p.pp.indL??0,-p.pp.ind1!)/20}pt`;
      if(p.pp.shd!=null) node.style.backgroundColor=color(p.pp.shd);
      for(const [side,css] of [['top','borderTop'],['right','borderRight'],['bottom','borderBottom'],['left','borderLeft']] as const) {
        const border=p.pp.borders?.[side]; if(border) node.style[css]=`${border.width}pt ${border.style} ${color(border.color)}`;
      }
    }
    if(p.marker) {
      node.style.paddingInlineStart=`${Math.max(0,p.pp?.indL??0,-(p.pp?.ind1??0))/20+(p.level??0)*12}pt`;
      node.append(element('span',p.marker+' '));
    }
    for(const r of p.runs) {node.append(run(r)); yield;}
    if(!node.childNodes.length) node.append(element('br'));
    yield;
  }
  const tables: Array<{wrap: HTMLElement; spacer: HTMLElement; table: HTMLTableElement}> = [];
  let frame: number | undefined;
  const resize = () => {
    frame=undefined; if(life.signal.aborted) return;
    for(const {wrap,spacer,table} of tables) {
      const scale=tableScale(tableMode,wrap.clientWidth,table.offsetWidth);
      table.style.transform=`scale(${scale})`; spacer.style.width=`${table.offsetWidth*scale}px`; spacer.style.height=`${table.offsetHeight*scale}px`;
    }
  };
  const schedule = () => {if(frame==null && !life.signal.aborted) frame=requestAnimationFrame(resize);};
  const observer=typeof ResizeObserver!=='undefined'?new ResizeObserver(schedule):undefined;
  const setTableMode = (next: TableMode) => {
    if(life.signal.aborted || (next!=='original' && next!=='fit')) return;
    tableMode=next; modeLabel(); schedule();
  };
  observer?.observe(body); life.listen(mode,'click',() => setTableMode(tableMode==='fit'?'original':'fit'));
  life.add(() => {observer?.disconnect(); if(frame!=null) cancelAnimationFrame(frame); tables.length=0;});
  function* nodes(): Generator<void> {
    for(const story of result.stories) {
      if(!story.text && !story.paragraphs.length) continue;
      body.append(element('h3',t(story.key))); yield;
      for(const block of blocks(story.paragraphs)) {
        if(block.type==='paragraph') {yield* paragraph(body,block.paragraph); continue;}
        if(block.uncertain) { body.append(element('p',t('complexTable'))); options.onWarning?.({code:'complexTable'}); }
        const wrap=element('div'),spacer=element('div'),table=element('table'),tbody=element('tbody');
        wrap.className='nfm-doc-table-scroll'; wrap.tabIndex=0; wrap.setAttribute('aria-label',t('table')); spacer.className='nfm-doc-table-space';
        if(block.columns.length) {
          const group=element('colgroup');
          for(const width of block.columns) {const col=element('col'); col.style.width=`${width}pt`; group.append(col);}
          table.append(group); table.style.width=`${block.columns.reduce((a,b)=>a+b,0)}pt`; table.style.tableLayout='fixed';
        }
        table.append(tbody); spacer.append(table); wrap.append(spacer); body.append(wrap); tables.push({wrap,spacer,table}); observer?.observe(table);
        for(const row of block.rows) {
          const tr=element('tr'); tbody.append(tr);
          for(const cell of row) {
            const td=element('td'); td.colSpan=cell.colSpan; td.rowSpan=cell.rowSpan;
            if(cell.shade!=null) td.style.backgroundColor=color(cell.shade);
            tr.append(td); for(const p of cell.paragraphs) yield* paragraph(td,p);
          }
          yield; // Large tables yield between rows as well as between runs.
        }
        schedule(); yield;
      }
      if(!story.paragraphs.length && story.text) {body.append(element('p',story.text)); yield;}
    }
    const unlinked=result.images.map((_,i)=>i).filter(i=>!linked.has(i));
    if(unlinked.length) {body.append(element('h3',t('unlinked'))); for(const i of unlinked) {body.append(image(i)); yield;}}
  }
  let batch=0, batches=0; const iterator=nodes();
  try { while(!iterator.next().done) { life.check(); if(++batch>=100) {batch=0; try {options.onBatch?.(++batches);} catch { /* observation cannot stop rendering */ } schedule(); await life.yield();} } life.check(); resize(); }
  finally { iterator.return(undefined); }
  return {setTableMode};
}
