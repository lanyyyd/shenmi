// No dependencies or real network. Exercise the event handlers installed by the actual eat.js.
const fs=require('node:fs'), vm=require('node:vm'), assert=require('node:assert/strict'), path=require('node:path');
const els=new Map();
function el(key) {
 if(!els.has(key)){
  const classes=new Set();
  const e={listeners:{},classList:{add:(v)=>classes.add(v),remove:v=>classes.delete(v),contains:v=>classes.has(v),toggle:()=>{}},style:{},innerHTML:'',textContent:'',value:'',dataset:{},hidden:false,
  addEventListener(type,f){this.listeners[type]=f;}, async fire(type){return this.listeners[type]?.call(this,{target:this});}};
  els.set(key,e);
 }return els.get(key)
}
const document={querySelector:el, querySelectorAll:()=>[]};
const ctx={document,window:{history:{state:{},replaceState(){}},addEventListener(){}},console,setTimeout,clearTimeout,fetch:async()=>({ok:true,text:async()=>'{}'})};
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(path.join(__dirname,'../web/js/eat.js'),'utf8'),ctx);
function deferred(){let resolve;return {promise:new Promise(r=>resolve=r),resolve:(x)=>resolve(x)}}
async function run(){
 await new Promise(r=>setImmediate(r));
 ctx.toast=()=>{};ctx.state.me={id:11};ctx.state.dishes=[{id:1,name:'测试',storeId:10}];
 const t={dishId:1,dishName:'测试',storeId:10};
 ctx.wheelDefs=[{id:1,kind:'food',revision:1,items:[],autoDishes:true,excludedDishIds:[],editable:true,name:'今天吃点啥'}];ctx.wheelDishes=ctx.state.dishes;ctx.wheelReady=true;
 ctx.activeWheel=()=>ctx.wheelDefs[0];ctx.loadWheels=async()=>true;
 let writes=[],block=deferred();
 ctx.API=async(p,o)=>{
  if(p.startsWith('/api/eat/candidate'))return {ok:true,candidate:t};
  if(p==='/api/eat/task/confirm'){writes.push([p,o.json]);await block.promise;return {ok:true,global:o.json.scope==='shared',task:t}}
  if(p==='/api/eat/task/rejoin'){writes.push([p]);return {ok:true,task:null};}
  return {};
 };
 ctx.spinToIndex=(i,n,cb)=>{ctx.spinning=false;el('#spinBtn').disabled=false;cb()};
 await ctx.doSpin();await ctx.doSpin();assert.deepEqual(writes,[]);assert.equal(ctx.state.task,null);
 ctx.showConfirmTask(t);await el('#infoSecondary').fire('click');assert.equal(writes.length,0);
 el('#wheelScope').value='personal';const send=el('#resultEatBtn').fire('click');
 await el('#resultEatBtn').fire('click');assert.equal(writes.length,1);assert.equal(writes[0][1].scope,'personal');
 block.resolve();await send;assert.equal(ctx.state.overridden,true);
 await el('#againBtn').fire('click');assert.equal(ctx.state.overridden,false);
 ctx.showConfirmTask(t);el('#modalScope').value='shared';await el('#infoPrimary').fire('click');
 assert.equal(writes[2][1].scope,'shared');assert.equal(el('#infoMask').classList.contains('show'),false);
 const opts={dishId:1,storeId:10};
 ctx.openReviewEditor(opts);const old=ctx.reviewDraft;
 let upl=deferred();ctx.uploadImage=async()=>await upl.promise;
 el('#rvFile').files=[{name:'old.png'}];const oldUpload=el('#rvFile').fire('change');
 assert.equal(el('#rvSubmit').disabled,true);
 await ctx.submitReview();assert.equal(writes.length,3);
 await el('#rvCancel').fire('click');ctx.openReviewEditor(opts);el('#rvComment').value='新草稿';
 upl.resolve('/uploads/old.png');await oldUpload;
 assert.equal(ctx.reviewDraft.images.length,0);assert.equal(el('#rvComment').value,'新草稿');
 ctx.uploadImage=async()=>{throw Error('失败')};el('#rvFile').files=[{name:'failed.png'}];
 await el('#rvFile').fire('change');assert.match(el('#rvUploadStatus').textContent,/失败/);
 assert.equal(el('#rvSubmit').disabled,false);
 ctx.uploadImage=async()=>'/uploads/new.png';el('#rvFile').files=[{name:'new.png'}];
 await el('#rvFile').fire('change');assert.equal(ctx.reviewDraft.images[0],'/uploads/new.png');
 ctx.API=async()=>{throw Error('保存失败')};await ctx.submitReview();
 assert.equal(ctx.reviewDraft.images[0],'/uploads/new.png');assert.equal(el('#rvComment').value,'新草稿');
 let posts=0;block=deferred();ctx.API=async(p,o)=>{if(o?.method==='POST'){posts++;assert.equal(o.json.images[0],'/uploads/new.png');await block.promise;}return {ok:true}};
 const sending=ctx.submitReview();await ctx.submitReview();assert.equal(posts,1);block.resolve();await sending;
 assert.equal(ctx.reviewDraft,null);
 console.log('PASS: eat.js real handlers with synthetic DOM/network: preview/reroll/cancel, explicit scopes and double-click protection, rejoin, pending upload, stale draft isolation, upload failure, retained input, submit retry.');
}
run().catch(e=>{console.error(e);process.exitCode=1});
