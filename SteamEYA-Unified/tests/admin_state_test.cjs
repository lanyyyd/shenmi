// Node-only tests of the production admin control flow, using synthetic DOM/fetch adapters.
const assert=require('node:assert/strict'),test=require('node:test'),vm=require('node:vm'),fs=require('node:fs'),path=require('node:path');
const web=path.join(__dirname,'../web/js');
function deferred(){let resolve;return {promise:new Promise(r=>resolve=r),resolve:v=>resolve(v)};}
function fixture(){
  const elements=new Map(),classes=()=>({set:new Set(),add(k){this.set.add(k);},remove(k){this.set.delete(k);},contains(k){return this.set.has(k);},toggle(k,on){if(on===undefined)on=!this.contains(k);if(on)this.add(k);else this.remove(k);}});
  function node(id=''){return {id,isConnected:true,disabled:false,classList:classes(),listeners:{},attrs:{},innerHTML:'',textContent:'',value:'',children:[],
    addEventListener(k,f){this.listeners[k]=f;},setAttribute(k,v){this.attrs[k]=v;},removeAttribute(k){delete this.attrs[k];},appendChild(o){this.children.push(o);},
    click(){return this.listeners.click?.({target:this});},focus(){doc.activeElement=this;},remove(){this.isConnected=false;},querySelector(){return null;},getAttribute(k){return this.attrs[k];}};}
  function install(ids){ids.forEach(id=>{const old=elements.get(id);if(old)old.isConnected=false;elements.set(id,node(id))});}
  const doc={readyState:'loading',getElementById:id=>elements.get(id)||null,addEventListener(){},removeEventListener(){},createElement(){return node();}};
  doc.body=node();const win={};const ctx={document:doc,window:win,URLSearchParams,AbortController,fetch:null,location:{hash:'#/saves'},setTimeout(){},clearTimeout(){},console};
  vm.createContext(ctx);vm.runInContext(fs.readFileSync(path.join(web,'admin.js'),'utf8'),ctx);
  const A=win.Admin,defs={},cleanups=[];A.page=(name,def)=>defs[name]=def;A.setHeader=()=>{};A.onCleanup=fn=>cleanups.push(fn);A.toast=()=>{};
  vm.runInContext(fs.readFileSync(path.join(web,'admin/pages/saves.js'),'utf8'),ctx);
  const savesIDs=['fGame','fQ','fSource','tbody','totalChip','refreshBtn','queryBtn'];
  function mount(){install(savesIDs);const controller=new AbortController();defs.saves.render(node(),controller.signal);return ()=>{controller.abort();cleanups.splice(0).forEach(fn=>fn());};}
  return {A,ctx,els:elements,node,install,mount};
}
const response=(data,status=200)=>({ok:status>=200&&status<300,status,json:async()=>data});
const flush=()=>new Promise(r=>setImmediate(r));
test('saves → users: even a transport that ignores cancellation cannot overwrite the users table',async()=>{
  const {ctx,els,mount,install}=fixture(),old=deferred(),started=deferred();
  ctx.fetch=async url=>{if(url==='/api/save/games')return response({games:[]});started.resolve();return old.promise;};
  const leave=mount();await started.promise;leave();install(['tbody']);els.get('tbody').innerHTML='用户表';
  old.resolve(response({saves:[{id:1,name:'旧结果'}],total:1}));await flush();
  assert.equal(els.get('tbody').innerHTML,'用户表');
});
test('two overlapping list filters keep latest result with bound ID',async()=>{
  const {ctx,els,mount}=fixture(),old=deferred(),started=deferred();
  ctx.fetch=async url=>{if(url==='/api/save/games')return response({games:[]});if(url.includes('q=new'))return response({saves:[{id:22,name:'NEW RESULT'}],total:1});started.resolve();return old.promise;};
  mount();await started.promise;els.get('fQ').value='new';await els.get('queryBtn').click();
  old.resolve(response({saves:[{id:11,name:'OLD RESULT'}],total:1}));await flush();
  assert.match(els.get('tbody').innerHTML,/NEW RESULT/);assert.doesNotMatch(els.get('tbody').innerHTML,/OLD RESULT/);
});
test('only one destructive action per resource across rerendered controls, unlocked on success/error',async()=>{
  const {A,node}=fixture(),gate=deferred(),b=node(),b2=node();let submits=0;
  const a=A.once('member:2',b,async()=>{submits++;await gate.promise;});
  assert.equal(b.disabled,true);await A.once('member:2',b2,async()=>{submits++});assert.equal(submits,1);
  gate.resolve();await a;assert.equal(b.disabled,false);
  await assert.rejects(A.once('member:2',b,async()=>{throw new Error('test')}));
  await A.once('member:2',b2,async()=>{submits++});assert.equal(submits,2);
});
test('HTTP/auth/connection/reply-format failures produce distinguishable errors',async()=>{
  const {A,ctx}=fixture();
  for(const [status,msg] of [[401,/登录已过期/],[403,/权限不足/],[500,/示例错误/]]) {
    ctx.fetch=async()=>response({detail:'示例错误'},status);await assert.rejects(A.api('/example'),msg);
  }
  ctx.fetch=async()=>{throw Error('offline')};await assert.rejects(A.api('/example'),/网络连接失败/);
  ctx.fetch=async()=>({ok:true,json:async()=>{throw Error('bad json')}});await assert.rejects(A.api('/example'),/无法识别/);
});
