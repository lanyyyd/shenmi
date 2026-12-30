"""Actual Go gateway and two independent ordinary member accounts. Loopback only."""
import asyncio,os,runpy,uuid
from urllib.parse import urlparse
from pathlib import Path
from playwright.async_api import async_playwright,expect
MOD=runpy.run_path(str(Path(__file__).with_name('gateway_browser_smoke.py')))
async def run(base,user,pw):
 async with async_playwright() as play:
  b=await play.chromium.launch(executable_path=os.getenv('CHROMIUM'),args=['--disable-background-networking'])
  errors=[]
  async def member(name,width):
   ctx=await b.new_context(viewport={'width':width,'height':750},reduced_motion='reduce')
   async def route(r):
    if urlparse(r.request.url).netloc!=urlparse(base).netloc:await r.abort()
    else:await r.continue_()
   await ctx.route('**/*',route)
   await ctx.add_init_script('''(()=>{
     const p=CanvasRenderingContext2D.prototype,clear=p.clearRect,arc=p.arc,fill=p.fillText;
     window.__wheelArcs=[];window.__wheelLabels=[];
     p.clearRect=function(...args){if(this.canvas.id==='wheelCanvas'){window.__wheelArcs=[];window.__wheelLabels=[];}return clear.apply(this,args);};
     p.arc=function(...args){if(this.canvas.id==='wheelCanvas')window.__wheelArcs.push([args[3],args[4]]);return arc.apply(this,args);};
     p.fillText=function(...args){if(this.canvas.id==='wheelCanvas')window.__wheelLabels.push(args[0]);return fill.apply(this,args);};
   })()''')
   p=await ctx.new_page();p.set_default_timeout(7000);p.on('pageerror',lambda e:errors.append(str(e)))
   await p.goto(base+'/');await p.locator('#tabReg').click();await p.locator('#regUser').fill(name);await p.locator('#regPass').fill(uuid.uuid4().hex);await p.locator('#authBtn').click()
   await p.wait_for_function('transportReady()');await p.goto(base+'/eat.html');await expect(p.locator('#app')).to_be_visible()
   await p.locator('[data-tab=wheel]').click();await expect(p.locator('#wheelSync')).to_contain_text('已同步')
   return ctx,p
  ca,a=await member('weight_owner',320);cf,f=await member('weight_friend',390)
  async def edit(p):await p.locator('#wheelEdit').click();await expect(p.locator('#wheelEditMask')).to_be_visible()
  async def save(p):await p.locator('#wheelSave').click();await expect(p.locator('#wheelEditMask')).to_be_hidden()
  def weight(p,idx):return p.locator(f'[data-weight-index="{idx}"]')
  async def fillweights(p,values):
   for i,v in enumerate(values):await weight(p,i).fill(str(v))
  async def checkweights(p,values):
   for i,v in enumerate(values):await expect(weight(p,i)).to_have_value(str(v))
  async def percentages(p,values):
   for i,v in enumerate(values):await expect(p.locator('[data-weight-pct]').nth(i)).to_have_text(v)
  async def expectlist(p,txt):await expect(p.locator('#drinkOptionList')).to_contain_text(txt,timeout=8500)
  # Preset editor really does not offer weighting.
  await edit(a);await expect(a.locator('#wheelWeightFields')).to_be_hidden();await a.locator('#wheelCancel').click()
  await a.locator('#wheelNew').click();await a.locator('#wheelName').fill('加权实测盘');await a.locator('#wheelItemsEdit').fill('小项\n不抽\n中项\n大项')
  await expect(a.locator('#wheelWeightRows input')).to_have_count(4);await checkweights(a,[1,1,1,1]);await percentages(a,['25%']*4)
  await fillweights(a,[0,0,0,0]);await expect(a.locator('#wheelWeightTotal')).to_contain_text('至少一个')
  await a.locator('#wheelSave').click();await expect(a.locator('#wheelEditStatus')).to_contain_text('至少一个');await expect(a.locator('#wheelEditMask')).to_be_visible()
  assert len((await (await ca.request.get(base+'/api/eat/wheels')).json())['wheels'])==2
  await weight(a,0).fill('0.001');await expect(a.locator('#wheelWeightTotal')).to_contain_text('两位小数')
  await weight(a,0).fill('-1');await expect(weight(a,0)).to_have_attribute('aria-invalid','true')
  await weight(a,0).fill('10001');await expect(weight(a,0)).to_have_attribute('aria-invalid','true')
  await a.locator('#wheelEqualWeights').click();await percentages(a,['25%']*4)
  # Ratios need not total 100. They are displayed as actual percentages.
  await fillweights(a,[1,0,3,4]);await expect(a.locator('#wheelWeightTotal')).to_contain_text('权重合计 8');await percentages(a,['12.5%','0%','37.5%','50%'])
  await a.locator('#wheelItemsEdit').fill('大项\n中项\n不抽\n小项');await checkweights(a,[4,3,0,1])
  await a.locator('#wheelItemsEdit').fill('大项\n中项\n不抽\n小项改名');await checkweights(a,[4,3,0,1])
  await a.locator('#wheelItemsEdit').fill('小项\n不抽\n中项\n大项');await fillweights(a,[12.5,0,37.5,50]);await percentages(a,['12.5%','0%','37.5%','50%'])
  await expect(a.locator('#wheelWeightTotal')).to_contain_text('权重合计 100')
  # All controls and percentage labels fit the 320px editor.
  assert await a.evaluate('document.documentElement.scrollWidth<=innerWidth')
  assert await a.locator('#wheelWeightRows').evaluate('e=>e.scrollWidth<=e.clientWidth+1')
  await a.locator('#wheelVisibility').select_option('selected');await a.locator('#wheelMemberSearch').fill('weight_friend');await expect(a.locator('#wheelMembers label')).to_have_count(1);await a.locator('#wheelMembers input').check()
  await save(a)
  custom=await a.locator('#customWheelSelect').input_value();cid=custom.split(':')[1]
  await f.locator('#customWheelSelect option[value="'+custom+'"]').wait_for(state='attached',timeout=8500);await f.locator('#customWheelSelect').select_option(custom)
  await expectlist(f,'小项 · 12.5%');await expectlist(f,'不抽 · 0%（不参与）');await expectlist(f,'中项 · 37.5%');await expectlist(f,'大项 · 50%')
  await expect(f.locator('#wheelEdit')).to_be_hidden();await expect(f.locator('#wheelCount')).to_contain_text('3 项可抽')
  record=(await (await cf.request.get(base+'/api/eat/wheels/'+cid)).json())['wheel']
  assert [x['weight'] for x in record['items']]==[12.5,0,37.5,50]
  assert (await cf.request.put(base+'/api/eat/wheels/'+cid,data={'revision':record['revision']})).status==403
  await a.reload();await a.locator('[data-tab=wheel]').click();await expect(a.locator('#customWheelSelect')).to_have_value(custom)
  await edit(a);await checkweights(a,[12.5,0,37.5,50]);await a.locator('#wheelCancel').click()
  print('PASS per-option decimals, normalized ratios, zero/all-zero and bounds, equal, reorder/rename, owner persistence and selected viewer sync on 320px',flush=True)
  # Actual canvas drawing receives the unequal arcs. Independently verify the right-hand pointer.
  arcs=await f.evaluate('window.__wheelArcs')
  import math
  assert len(arcs)==3,arcs
  for arc,pct in zip(arcs,[.125,.375,.5]):assert abs((arc[1]-arc[0])/(2*math.pi)-pct)<1e-9,(arc,pct)
  async def draw(page,r,name,weights,animate=False):
   await page.evaluate('(r)=>{Math.random=()=>r}',r)
   await page.locator('#spinBtn').click()
   if animate:await page.wait_for_function('document.querySelector("#wheelCanvas").getAnimations().length===1')
   await expect(page.locator('#plainWheelName')).to_have_text(name)
   # Independent evaluator: derive hit from right-hand pointer and numeric source weights.
   angle=await page.evaluate('((-wheelRotation%(2*Math.PI))+2*Math.PI)%(2*Math.PI)')
   position=angle/(2*math.pi)*sum(v for _,v in weights)
   cum=0;hit=None
   for label,w in weights:
    cum+=w
    if w>0 and position<cum:
     hit=label;break
   assert hit==name,(hit,name,angle,position)
  states=[('小项',12.5),('不抽',0),('中项',37.5),('大项',50)]
  for r,name in [(0,'小项'),(.124999,'小项'),(.125,'中项'),(.499999,'中项'),(.5,'大项'),(.999999,'大项')]:
   await draw(f,r,name,states)
  await f.emulate_media(reduced_motion='no-preference');await draw(f,.2,'中项',states,True)
  print('PASS actual painted arcs 12.5/37.5/50; zero skipped; deterministic boundary draws and full-motion pointer consistent',flush=True)
  # While the recipient spins, update only the weights (same names). Poll must invalidate old result.
  await edit(a);await fillweights(a,[0,0,0,1]);await f.evaluate('Math.random=()=>0.02');await f.locator('#spinBtn').click()
  await f.wait_for_function('document.querySelector("#wheelCanvas").getAnimations().length===1')
  await save(a);await f.evaluate('window.dispatchEvent(new Event("focus"))')
  await expectlist(f,'大项 · 100%');await f.wait_for_function('document.querySelector("#wheelCanvas").getAnimations().length===0')
  await f.wait_for_timeout(3000);await expect(f.locator('#plainWheelName')).to_have_count(0)
  await f.emulate_media(reduced_motion='reduce');await draw(f,.99999,'大项',[('小项',0),('不抽',0),('中项',0),('大项',1)])
  arcs=await f.evaluate('window.__wheelArcs');assert len(arcs)==1 and abs(arcs[0][1]-arcs[0][0]-2*math.pi)<1e-10
  # Very small slices remain mathematically exact but do not carry overlapping labels.
  await edit(a);await fillweights(a,[.01,0,0,10000]);await save(a)
  await expectlist(f,'小项 · <0.01%')
  assert '小项' not in await f.evaluate('window.__wheelLabels')
  await draw(f,0,'小项',[('小项',.01),('不抽',0),('中项',0),('大项',10000)])
  print('PASS weight-only update cancels old animation, single positive full circle, tiny slice skips text and stops correctly',flush=True)
  await edit(a);await a.locator('#wheelVisibility').select_option('private');await save(a)
  await expect(f.locator('#customWheelSelect option[value="'+custom+'"]')).to_have_count(0,timeout=8500)
  assert (await cf.request.get(base+'/api/eat/wheels/'+cid)).status==404
  await expect(f.locator('#plainWheelName')).to_have_count(0)
  await edit(a);await checkweights(a,[.01,0,0,10000]);await a.locator('#wheelCancel').click()
  print('PASS selected share withdrawal removes weighted options/results and owner can still edit',flush=True)
  assert not errors,errors;await b.close()
if __name__=='__main__':MOD['main'].__globals__['run']=run;asyncio.run(MOD['main']())
