// Execute the actual shared probability/geometry helpers in a deterministic sandbox.
const fs=require('node:fs'),path=require('node:path'),vm=require('node:vm'),assert=require('node:assert/strict');
const src=fs.readFileSync(path.join(__dirname,'../web/js/eat.js'),'utf8');
const start=src.indexOf('var WHEEL_TAU='),end=src.indexOf('function renderWheelControls()',start);
assert(start>=0&&end>start);const c={};vm.createContext(c);vm.runInContext(src.slice(start,end),c);
const items=[{weight:12.5},{weight:0},{weight:37.5},{weight:50}];
const idx=r=>c.pickWeightedIndex(items,r),near=(a,b)=>assert(Math.abs(a-b)<1e-12, a+' != '+b);
assert.equal(idx(0),0);assert.equal(idx(.12499999),0);assert.equal(idx(.125),2);assert.equal(idx(.49999999),2);assert.equal(idx(.5),3);assert.equal(idx(.99999999),3);
let sectors=c.wheelSegments(items);
assert.equal(sectors.length,3);for(let k=0;k<sectors.length;k++){
 let v=sectors[k];assert.equal(c.pickWeightedIndex(items,v.mid/(2*Math.PI)),v.index);
 if(k)near(v.a0,sectors[k-1].a1);
}
near(sectors[0].a0,0);near(sectors[0].a1,Math.PI/4);near(sectors[1].a1,Math.PI);near(sectors[2].a1,2*Math.PI);
assert.equal(c.pickWeightedIndex([{weight:0},{weight:.01},{weight:0}],.99999999),1);
assert.equal(c.pickWeightedIndex([{weight:0},{weight:0}],0),-1);
assert.equal(c.pickWeightedIndex([{},{}],.25),0);assert.equal(c.pickWeightedIndex([{},{}],.5),1);
assert.equal(c.wheelWeightUnits(0),0);assert.equal(c.wheelWeightUnits(.01),1);assert.equal(c.wheelWeightUnits(10000),1000000);
for(const n of [-.01,.001,10000.01,Infinity,NaN,''])assert.equal(c.wheelWeightUnits(n),null);
assert.equal(c.percentLabel(1,1000001),'<0.01%');assert.equal(c.percentLabel(1000000,1000001),'>99.99%');assert.equal(c.percentLabel(0,10000),'0%');
let seed=0x89ec1234,count=[0,0,0,0],N=100000;
for(let i=0;i<N;i++){seed=(Math.imul(seed,1664525)+1013904223)>>>0;count[idx(seed/4294967296)]++;}
const expect=[.125,0,.375,.5];
assert.equal(count[1],0);expect.forEach((v,i)=>assert(Math.abs(count[i]/N-v)<.007));
console.log('PASS weighted exact boundaries, cumulative geometry, legacy equal, zero/single, validation, and deterministic 100k distribution',count);
