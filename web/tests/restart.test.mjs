import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const compiled = await build({
  stdin: { contents: [
    "import React from 'react';",
    "import { renderToStaticMarkup } from 'react-dom/server';",
    "import { translator } from './src/i18n';",
    "import { RestartButton } from './src/settings/RestartButton';",
    "export * from './src/settings/restart';",
    "export const render = (lang,props) => renderToStaticMarkup(React.createElement(RestartButton, { ...props, t: translator(lang) }));",
    "export {translator};"
  ].join('\n'), resolveDir: fileURLToPath(new URL('..', import.meta.url)), loader: 'tsx' },
  bundle: true, write: false, format: 'esm', platform: 'browser',
  define: { 'process.env.NODE_ENV': '"production"' }
});
const api = await import('data:text/javascript;base64,' + Buffer.from(compiled.outputFiles[0].text).toString('base64'));
const ticket = 'a'.repeat(32);
const revision = 'b'.repeat(64);

test('only a configured host offers restart, dirty settings and active requests block it', () => {
  const config = {settings: {}};
  assert.equal(api.render('zh-CN',{config}),'');
  config.restart_available = true;
  assert.match(api.render('zh-CN',{config}), /重启服务/);
  assert.match(api.render('zh-CN',{config,pending:true}), /应用更改并重启/);
  assert.match(api.render('en',{config,dirty:true}), /disabled/);
  assert.match(api.render('zh-HK',{config,busy:true}), /disabled/);
  for (const lang of ['zh-CN','zh-HK','en']) {
    for (const key of Object.values(api.restartLabels)) assert.notEqual(api.translator(lang)(key),key);
  }
});

test('a lost response, temporary proxy errors and old readiness never replay the restart',async t=>{
  let sent=0, polls=0;
  const states=[];
  t.mock.method(globalThis,'fetch',async (url,init)=>{
    if(url.endsWith('restart')){
      sent++;
      assert.deepEqual(JSON.parse(init.body),{revision,receipt:ticket});
      assert.equal(init.headers.get('X-NFM-Request'),'1');
      throw new Error('connection lost');
    }
    assert.equal(url,'./readyz');
    assert.equal(init.headers['X-NFM-Restart'],ticket);
    assert.equal(init.credentials,'omit');
    polls++;
    if(polls===1)return new Response('',{status:502});
    if(polls===2)return Response.json({status:'ok'});
    return Response.json({status:'ok',restart:polls===3?'restarting':'ready'});
  });
  const result=await api.applyRestart(revision,ticket,new AbortController().signal,s=>states.push(s),async()=>{});
  assert.equal(result,'ready');
  assert.deepEqual(states,['checking','restarting']);
  assert.equal(sent,1);
  assert.equal(polls,4);
});

test('stale revision, cooldown and disconnected helper fail without polling', async t=>{
  for(const [error,expected] of [['precondition_failed','revision_changed'],['restart_busy','restart_busy'],['restart_unavailable','restart_unavailable']]){
    const fetch=t.mock.method(globalThis,'fetch',async ()=>Response.json({error:{code:error}},{status:409}));
    const result=await api.applyRestart(revision,ticket,new AbortController().signal,()=>{},async()=>assert.fail('unexpected polling'));
    assert.equal(result,expected);
    assert.equal(fetch.mock.callCount(),1);
    fetch.mock.restore();
  }
});

test('task conflicts, rollback and partial activation are distinct from success',async t=>{
  for(const state of ['active_transfer','invalid_directory','partial','restored','failed','deployment_changed']){
    const fetch=t.mock.method(globalThis,'fetch',async url=>Response.json(url.endsWith('restart')?{accepted:true}:{status:'ok',restart:state}));
    assert.equal(await api.applyRestart(revision,ticket,new AbortController().signal,()=>{},async()=>{}),state);
    fetch.mock.restore();
  }
});

test('leaving the settings page stops polling without a new request',async t=>{
  const controller=new AbortController();
  const fetch=t.mock.method(globalThis,'fetch',async ()=>Response.json({accepted:true}));
  await api.applyRestart(revision,ticket,controller.signal,()=>{},async()=>controller.abort());
  assert.equal(fetch.mock.callCount(),1);
});

test('only explicit watch quota confirmation adds the fixed action',async t=>{
  const sent=[];
  t.mock.method(globalThis,'fetch',async(url,init)=>{
    if(url.endsWith('restart')){
      sent.push(JSON.parse(init.body));
      return Response.json({accepted:true});
    }
    return Response.json({status:'ok',restart:'ready'});
  });
  await api.applyRestart(revision,ticket,new AbortController().signal,()=>{},async()=>{},true);
  assert.deepEqual(sent,[{revision,receipt:ticket,raise_watch_limit:true}]);
});
