// Real batch functions, deterministic viewport + acknowledged read snapshot. No network.
const fs=require('node:fs'),vm=require('node:vm'),assert=require('node:assert/strict'),path=require('node:path');
const baseline=process.argv.includes('--baseline');
const src=baseline?fs.readFileSync(0,'utf8'):fs.readFileSync(path.join(__dirname,'../web/js/app.js'),'utf8');
const code=src.slice(src.indexOf('let unreadLoaded = false;'),src.indexOf('function renderChatJumps()'));
assert.ok(code.length>5000);
const rows=[1,2,3].map((id)=>({dataset:{id:String(id),createdAt:String(id),fromId:'2'},getBoundingClientRect:()=>({top:10,bottom:25})}));
const box={scrollTop:0,getBoundingClientRect:()=>({top:0,bottom:100}),querySelectorAll:()=>rows};
const c={document:{hidden:false,hasFocus:()=>true,querySelector:()=>null},currentRoom:'group',ME:{id:1},n:3,ownReadByRoom:new Map(),$:()=>box,markReadTimer:0,clearTimeout,marked:[],compareChatMessages:(a,b)=>a.id-b.id};vm.createContext(c);
vm.runInContext("function unreadOf(){return n;} function markRead(r,id){marked.push(id);}"+code,c);
vm.runInContext('unreadBatchReset(currentRoom);unreadBatchCheckFirstVisible();',c);
assert.deepEqual(c.marked,[3]);assert.equal(vm.runInContext('unreadRemaining()',c),0);
vm.runInContext('n=0;unreadBatchSync();n=2;unreadBatchSync();',c);
assert.equal(vm.runInContext('unreadRemaining()',c),baseline?0:2);
console.log(baseline?'REPRO: acknowledged clear hides subsequent unread batch':'PASS: new batch shows after prior batch was cleared by first-visible message and acknowledged');
