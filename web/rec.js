'use strict';
// ---------- 部位 ----------
const PART_COLORS=['#38bdf8','#8b5cf6','#f59e0b','#10b981','#f43f5e','#0ea5e9','#d946ef','#64748b'];
const PART_ICONS=['M4 22h30M8 16h22M12 10h14','M12 9a7 7 0 1014 0a7 7 0 10-14 0M13 22a6 6 0 1012 0a6 6 0 10-12 0','M6 6l26 18M32 6L6 24','M7 25h24v-6H7zM9 19v-6h20v6M11 13V7h16v6','M19 3l14 5c0 11-5 16-14 20C10 24 5 19 5 8z','M7 5h24v20H7z','M19 4l15 22H4z','M19 3a12 12 0 100 24a12 12 0 100-24'];
function partIcon(i){
  const ns='http://www.w3.org/2000/svg', s=document.createElementNS(ns,'svg'), p=document.createElementNS(ns,'path');
  s.setAttribute('viewBox','0 0 38 30'); p.setAttribute('d',PART_ICONS[i%PART_ICONS.length]);
  p.setAttribute('fill','none'); p.setAttribute('stroke',PART_COLORS[i%PART_COLORS.length]); p.setAttribute('stroke-width','3'); s.append(p); return s;
}
// 常見部位固定顏色與圖示，其他依順序
const partStyle = (name,i) => { const k=['送紙','印刷','開槽','堆疊','安全'].findIndex(w=>name.includes(w)); return k<0 ? [0,1,2,3,5,6,7][i%7] : [0,1,2,3,4][k]; };
const partsOf = items => [...new Set(items.map(x=>x.part||'其他'))];
// 異常清單裡的軟元件，用來判斷哪一個部位要變紅
const alarmKeys = () => new Set(S.project.alarms.map(a=>plcName(a.plc)+'|'+a.dev));

// items: [{part,name,sub,type,key(PLC名|軟元件),item(即時資料鍵)}]
function partBoard(items){
  const parts=partsOf(items);
  return h('div',{class:'board'},
    h('div',{class:'flow'}, parts.map((p,i)=>[i>0&&h('span',{class:'arrow'},'▸'), h('div',{class:'node','data-part':p}, partIcon(partStyle(p,i)), p)])),
    h('div',{class:'parts'}, parts.map((p,i)=>h('div',{class:'card part','data-part':p, style:'--pc:'+PART_COLORS[partStyle(p,i)]},
      h('h3',{}, p, h('span',{class:'warn'},'⚠ 異常')),
      items.map((x,j)=>(x.part||'其他')!==p ? null : h('div',{class:'sig', 'data-item':x.type==='bit'&&x.item, 'data-i':j, 'data-key':x.key, 'data-type':x.type},
        x.type==='bit' && h('span',{class:'lamp'},'--'),
        h('span',{class:'sname'}, x.name||x.sub, h('small',{}, x.sub)),
        x.type!=='bit' && h('b',{class:'num', 'data-item':x.item},'--')))))));
}
function markParts(root){
  const keys=alarmKeys();
  const hit=new Set([...root.querySelectorAll('.sig.on')].filter(el=>keys.has(el.dataset.key)).map(el=>el.closest('.part').dataset.part));
  root.querySelectorAll('.node, .part').forEach(el=>el.classList.toggle('hit', hit.has(el.dataset.part)));
}

// ---------- 機台總覽（即時） ----------
function lineView(){
  if(needPLC()) return needPLC();
  if(!S.project.rec.length) return emptyRec();
  return partBoard(S.project.rec.map(x=>({part:x.part, name:x.name, sub:(S.project.plcs.length>1?plcName(x.plc)+' ':'')+x.dev, type:x.type||'bit',
    key:plcName(x.plc)+'|'+x.dev, item:itemKey(x.plc,x.dev,x.type||'bit',x.format)})));
}
const SAMPLE_ITEMS=[['送紙部','送紙離合器','Y0','bit'],['送紙部','缺紙偵測','X4','bit'],['印刷部','主馬達運轉','Y1','bit'],['印刷部','主馬達電流','D202','u16'],['印刷部','線速度','D200','u16'],['開槽部','刀軸到位','X5','bit'],['堆疊部','堆疊台上限','X6','bit'],['堆疊部','生產數量','D210','u32'],['安全','安全門關閉','X7','bit'],['安全','過載跳脫','X1','bit']];
const sampleItems = plc => SAMPLE_ITEMS.map(([part,name,dev,type])=>({id:uid(), part, name, plc, dev, type, format:''}));
function emptyRec(){
  return h('div',{class:'empty'}, h('p',{},'還沒有「擷取項目」。設定好要記錄哪些軟元件，異常出現時才會記下來。'),
    h('div',{class:'tools', style:'justify-content:center'},
      h('button',{class:'primary', onclick:()=>act(save(p=>p.rec.push(...sampleItems(p.plcs[0].id))))},'載入範例項目'),
      h('button',{onclick:()=>importDialog('rec')},'匯入 Excel'),
      h('button',{onclick:()=>recItemsDialog()},'自己新增')));
}

// ---------- 設定 ----------
const secText = s => s>=60 ? Math.floor(s/60)+' 分'+(s%60?' '+s%60+' 秒':'鐘') : s+' 秒';
function recCfgDialog(){
  const c=S.project.recCfg;
  const f={before:input(c.before,{type:'number', min:0, max:300}), after:input(c.after,{type:'number', min:0, max:300}),
    interval:select([200,500,1000,2000,5000,10000].map(v=>[String(v), v/1000+' 秒']).concat([200,500,1000,2000,5000,10000].includes(c.interval)?[]:[[String(c.interval), c.interval/1000+' 秒']]), String(c.interval))};
  modal('採樣時間設定', [
    h('div',{class:'fields'}, field('異常前要留幾秒（0～300）',f.before), field('異常後要錄幾秒（0～300）',f.after), field('多久取樣一次',f.interval)),
    h('p',{},'異常前的資料會馬上存起來；異常後的部分要等時間到才完整。比取樣間隔短的訊號可能錄不到。'),
    h('p',{},'改了設定，只影響之後的異常。')],
  ()=>{ const n=v=>v.value.trim()===''?NaN:Number(v.value); const b=n(f.before), a=n(f.after);
    if(!Number.isInteger(b)||!Number.isInteger(a)) throw new Error('秒數請填整數');
    return save(p=>p.recCfg={before:b, after:a, interval:Number(f.interval.value)}); });
}
function recItemsDialog(){
  const list=clone(S.project.rec), body=h('tbody',{});
  const all=[['bit','位'], ...Object.entries(TYPES).filter(t=>t[0]!=='bit')];
  const cell=(x,k,label,attrs)=>h('td',{}, input(x[k], Object.assign({'aria-label':label, placeholder:label, oninput:e=>x[k]=k==='dev'?up(e.target):e.target.value}, attrs||{})));
  const draw=()=>body.replaceChildren(...list.map((x,i)=>h('tr',{},
    cell(x,'part','部位'), h('td',{}, plcSelect(x.plc,{'aria-label':'PLC', onchange:e=>x.plc=e.target.value})), cell(x,'dev','軟元件'), cell(x,'name','名稱'),
    h('td',{}, select(all, x.type||'bit', {'aria-label':'類型', onchange:e=>x.type=e.target.value})), cell(x,'format','樣式'),
    h('td',{}, h('button',{type:'button','aria-label':'上移', onclick:()=>{move(list,i,-1);draw();}},'↑'), h('button',{type:'button','aria-label':'下移', onclick:()=>{move(list,i,1);draw();}},'↓'),
      h('button',{type:'button', class:'danger','aria-label':'刪除這項', onclick:()=>{list.splice(i,1);draw();}},'✕')))));
  draw();
  const last=()=>list[list.length-1]||{plc:S.project.plcs[0].id, part:''};
  modal('擷取項目（異常時要記錄的軟元件）', [
    h('div',{class:'edit'}, h('table',{}, h('thead',{}, h('tr',{}, ['部位','PLC','軟元件','名稱','類型','樣式',''].map(t=>h('th',{},t)))), body)),
    h('div',{class:'tools'},
      h('button',{type:'button', onclick:()=>{ list.push({id:uid(), part:last().part, plc:last().plc, dev:'', name:'', type:'bit', format:''}); draw(); }},'＋ 新增一項'),
      h('button',{type:'button', class:'danger', onclick:()=>{ list.length=0; draw(); }},'全部清掉'))],
  ()=>save(p=>p.rec=list.filter(x=>x.dev)));
}
function exportRecItems(){
  xlsx(S.project.name+'_擷取項目.xlsx', S.project.rec.map((x,i)=>({seq:i+1, part:x.part, plc:plcName(x.plc), dev:x.dev, name:x.name, type:x.type||'bit', format:x.format})));
}
function importRecordFile(){
  const file=h('input',{type:'file', accept:'.json'});
  modal('匯入異常紀錄檔', [field('選擇之前「匯出紀錄檔」存下來的 .json', file)], async()=>{
    if(!file.files[0]) throw new Error('請選擇檔案');
    let data; try{ data=JSON.parse(await file.files[0].text()); }catch(e){ throw new Error('這不是本系統匯出的異常記錄檔'); }
    await api('/api/event/import', data); toast('已匯入'); loadEvents(true);
  }, '匯入');
}

// ---------- 紀錄清單 ----------
let eventsAt=0, eventsKey='';
async function loadEvents(force){
  eventsAt=Date.now();
  let list; try{ list=await api('/api/events'); }catch(e){ return; }
  const box=$('#events'); if(!box) return;
  const k=JSON.stringify(list); if(!force && k===eventsKey && box.childElementCount) return; eventsKey=k;
  box.replaceChildren(...(list.length ? list.map(e=>h('button',{class:'ev', 'data-ev':e.id, onclick:()=>eventMenu(e)},
      h('span',{class:'ico'},'⚡'), h('span',{}, h('b',{}, e.name||e.dev), h('small',{}, e.plc+' '+e.dev+'・'+fmtTime(e.at))),
      !e.done && h('span',{class:'recording'},'● 錄製中'), h('span',{class:'go'},'›')))
    : [h('div',{class:'empty'},'還沒有異常紀錄。異常清單裡的軟元件一 ON，就會自動記一筆。')]));
}
function eventMenu(e){
  const item=(t,fn,cls)=>h('button',{type:'button', class:'choice '+(cls||''), onclick:()=>{ m.close(); fn(); }},t);
  const m=modal((e.name||e.dev)+'　'+fmtTime(e.at), [
    h('p',{},'這筆錄了：異常前 '+secText(e.before)+'、異常後 '+secText(e.after)+(e.done?'':'（還在錄）')),
    item('📍 看發生當下的狀態', ()=>openReplay(e.id,0)),
    item('⏪ 回放前後 5 秒', ()=>openReplay(e.id,5)),
    item('⏪ 回放前後 10 秒', ()=>openReplay(e.id,10)),
    item('🎞 回放前後 1 分鐘', ()=>openReplay(e.id,60)),
    item('🎞 回放前後 5 分鐘', ()=>openReplay(e.id,300)),
    item('📤 匯出成 Excel 可開的表（CSV）', async()=>{ try{ download('異常紀錄_'+stamp(e.at)+'.csv', await api('/api/event/csv?id='+e.id)); }catch(x){ toast(x.message,true); } }),
    item('📦 匯出紀錄檔（可再匯入）', async()=>{ try{ download('異常紀錄_'+stamp(e.at)+'.json', new Blob([JSON.stringify(await api('/api/event?id='+e.id))],{type:'application/json'})); }catch(x){ toast(x.message,true); } }),
    item('🗑 刪除這一筆', ()=>confirmDialog('刪除這筆紀錄？無法復原。', async()=>{ await api('/api/event/delete',{id:e.id}); loadEvents(true); }), 'danger')]);
}
const stamp = ms => { const d=new Date(ms), z=n=>String(n).padStart(2,'0'); return ''+d.getFullYear()+z(d.getMonth()+1)+z(d.getDate())+'_'+z(d.getHours())+z(d.getMinutes())+z(d.getSeconds()); };

function recView(){
  if(S.replay && S.replay.project!==S.project.id) S.replay=null;
  if(S.replay) return replayView();
  if(needPLC()) return needPLC();
  eventsKey='';
  setTimeout(()=>loadEvents(true));
  const c=S.project.recCfg;
  return [
    h('div',{class:'tools'},
      h('button',{class:'primary', id:'cfgBtn', onclick:recCfgDialog},'⏱ 採樣時間：前 '+secText(c.before)+'／後 '+secText(c.after)+'／每 '+c.interval/1000+' 秒'),
      h('button',{onclick:recItemsDialog},'✎ 擷取項目（'+S.project.rec.length+' 項）'),
      h('button',{onclick:()=>importDialog('rec')},'匯入項目 Excel'),
      h('button',{onclick:exportRecItems},'匯出項目 Excel'),
      h('button',{onclick:importRecordFile},'匯入紀錄檔'),
      h('button',{class:'danger end', onclick:()=>confirmDialog('刪除這個專案的全部異常紀錄？無法復原。', async()=>{ await api('/api/event/delete',{all:true}); loadEvents(true); })},'全部刪除')),
    !S.project.rec.length && emptyRec(),
    !S.project.alarms.length && h('div',{class:'empty', style:'margin-bottom:10px'},'「異常畫面」還沒有異常清單，沒有清單就不會觸發記錄。'),
    h('p',{class:'hint'},'點一筆紀錄，選擇要看什麼'),
    h('div',{id:'events'}),
  ];
}

// ---------- 回放 ----------
async function openReplay(id, sec){
  let ev; try{ ev=await api('/api/event?id='+id); }catch(e){ return toast(e.message,true); }
  const first=ev.t[0]/1000, last=ev.t[ev.t.length-1]/1000;
  const a=sec?Math.max(-sec,first):0, b=sec?Math.min(sec,last):0;
  S.replay={ev, sec, a, b, now:sec?Math.max(a,-5):0, zoom:0, speed:1, timer:null, project:S.project.id};
  S.tab='rec'; render(); window.scrollTo(0,0);
}
const findLast = (n, ok) => { let lo=0, hi=n-1, r=-1; while(lo<=hi){ const m=(lo+hi)>>1; if(ok(m)){ r=m; lo=m+1; } else hi=m-1; } return r; };
function valueAt(ev, i, t){ // t 秒
  const k=findLast(ev.t.length, j=>ev.t[j]<=t*1000+0.5); if(k<0) return '';
  const c=ev.c[i], p=findLast(c.length, j=>c[j][0]<=k); return p<0?'':c[p][1];
}
const clockText = t => { const a=Math.abs(t), g=t>0.05?'+':t<-0.05?'-':''; return a<60 ? g+a.toFixed(1)+' 秒' : g+Math.floor(a/60)+' 分 '+(a%60).toFixed(1)+' 秒'; };
const viewRange = R => R.zoom ? [R.now-R.zoom, R.now+R.zoom] : [R.a, R.b];
function wavePath(R, i){
  const ev=R.ev, c=ev.c[i], [va,vb]=viewRange(R), X=ms=>((ms/1000-va)/((vb-va)||1)*1000).toFixed(1);
  const bit=ev.items[i].type==='bit';
  let min=0, max=1;
  if(!bit){ const n=c.map(p=>Number(p[1])).filter((v,j)=>c[j][1]!=='' && isFinite(v)); min=Math.min(...n); max=Math.max(...n); if(!(max>min)){ max=min+1; min=min-1; } }
  const Y=v=>(26-(Number(v)-min)/(max-min)*22).toFixed(1);
  let d='', pen=false;
  c.forEach((p,j)=>{
    const x=X(ev.t[p[0]]), nx=X(ev.t[j+1<c.length?c[j+1][0]:ev.t.length-1]);
    if(p[1]===''){ pen=false; return; }
    d+=(pen?'L':'M')+x+' '+Y(p[1])+'H'+nx; pen=true;
  });
  return d;
}
function changeList(ev){
  const out=[];
  ev.items.forEach((it,i)=>{ if(it.type!=='bit') return; for(let j=1;j<ev.c[i].length;j++){ const [k,v]=ev.c[i][j]; if(v!==''&&ev.c[i][j-1][1]!=='') out.push({t:ev.t[k]/1000, name:it.name||it.dev, v}); } });
  return out.sort((a,b)=>a.t-b.t);
}
function replayItems(ev){
  return ev.items.map(it=>({part:it.part, name:it.name, sub:it.plc+' '+it.dev, type:it.type, key:it.plc+'|'+it.dev}));
}
function replayView(){
  const R=S.replay, ev=R.ev;
  clearInterval(R.timer); R.timer=null;
  const back=h('button',{onclick:()=>{ stopPlay(); S.replay=null; render(); }},'‹ 回紀錄清單');
  const title=h('h2',{}, (ev.name||ev.dev)+'・'+(R.sec?'前後 '+secText(R.sec):'當下狀態'));
  const sub=h('p',{class:'hint'}, fmtTime(ev.at)+'　實際可看範圍：'+(R.sec?clockText(R.a)+' ～ '+clockText(R.b):'異常瞬間')+(ev.done?'':'（還在錄，稍後按重新讀取）'));
  const reread=!ev.done && h('button',{onclick:()=>openReplay(ev.id,R.sec)},'重新讀取');
  const board=h('div',{id:'board'}, partBoard(replayItems(ev)));
  setTimeout(()=>seek(R.now));
  if(!R.sec) return [h('div',{class:'tools'}, back, reread), title, sub, board];
  const btn=(t,fn,id)=>h('button',{id, onclick:fn},t);
  const jump=d=>{ stopPlay(); const c=changeList(ev).map(x=>x.t).filter(t=>t>=R.a&&t<=R.b); const n=d>0?c.find(t=>t>R.now+1e-3):c.reverse().find(t=>t<R.now-1e-3); if(n!==undefined) seek(n); };
  const zooms=[[0,'全部'],[30,'1 分鐘'],[5,'10 秒']].filter(z=>z[0]*2<R.b-R.a);
  const before=changeList(ev).filter(x=>x.t<=0.001 && x.t>=R.a).slice(-8);
  return [
    h('div',{class:'tools'}, back, reread),
    h('div',{class:'card replay'}, title, sub,
      h('div',{class:'tools'}, h('b',{id:'rt'}), btn('▶ 播放', togglePlay, 'play'), btn('◀ 上個變化', ()=>jump(-1)), btn('下個變化 ▶', ()=>jump(1)),
        btn('異常瞬間', ()=>{ stopPlay(); seek(0); }),
        btn('速度 '+R.speed+'x', e=>{ R.speed={1:4,4:16,16:0.25,0.25:0.5,0.5:1}[R.speed]; e.target.textContent='速度 '+R.speed+'x'; })),
      h('div',{class:'tools'}, '時間軸顯示：', zooms.map(z=>h('button',{class:R.zoom===z[0]?'on':'', 'data-zoom':z[0], onclick:()=>{ R.zoom=z[0]; render(); }},z[1])), h('small',{},'按住波形左右拖')),
      h('input',{type:'range', id:'slider', min:R.a, max:R.b, step:'any', value:R.now, 'aria-label':'時間軸', oninput:e=>{ stopPlay(); seek(Number(e.target.value)); }}),
      h('div',{class:'waves'}, ev.items.map((it,i)=>h('div',{class:'tr'}, h('span',{}, it.name||it.dev), waveSvg(it), h('b',{'data-v':i}))))),
    board,
    h('div',{class:'card'}, h('h2',{},'異常前的變化順序'), before.length
      ? h('div',{class:'order'}, before.map(x=>h('button',{onclick:()=>{ stopPlay(); seek(x.t); }}, clockText(x.t)+'　'+x.name+' → '+(x.v==='1'?'ON':'OFF'))))
      : h('p',{},'這段時間內位元訊號沒有變化')),
  ];
}
function waveSvg(it){
  const ns='http://www.w3.org/2000/svg', s=document.createElementNS(ns,'svg');
  s.setAttribute('viewBox','0 0 1000 30'); s.setAttribute('preserveAspectRatio','none'); s.setAttribute('class','wave '+(it.type==='bit'?'b':'n'));
  for(const c of ['sg','al','cur']){ const p=document.createElementNS(ns,'path'); p.setAttribute('class',c); p.setAttribute('vector-effect','non-scaling-stroke'); p.setAttribute('fill','none'); s.append(p); }
  return s;
}
function seek(t){
  const R=S.replay, board=$('#board'); if(!R||!board) return;
  R.now=Math.max(R.a, Math.min(R.b, Math.round(t*1000)/1000));
  const ev=R.ev, vals=ev.items.map((it,i)=>valueAt(ev,i,R.now));
  board.querySelectorAll('.sig').forEach(el=>{
    const v=vals[el.dataset.i];
    if(el.dataset.type==='bit'){ el.classList.toggle('on', v==='1'); el.classList.toggle('stale', v===''); el.querySelector('.lamp').textContent=v===''?'--':v==='1'?'ON':'OFF'; }
    else el.querySelector('.num').textContent=v===''?'--':v;
  });
  markParts(board);
  if(!R.sec) return;
  $('#rt').textContent=clockText(R.now); $('#slider').value=R.now;
  const [va,vb]=viewRange(R), line=x=>{ const p=(x-va)/((vb-va)||1)*1000; return p<0||p>1000?'':'M'+p+' 0V30'; };
  document.querySelectorAll('.wave').forEach((w,i)=>{
    const sg=w.querySelector('.sg'), k=va+','+vb; if(sg.dataset.k!==k){ sg.dataset.k=k; sg.setAttribute('d',wavePath(R,i)); }
    w.querySelector('.al').setAttribute('d',line(0)); w.querySelector('.cur').setAttribute('d',line(R.now));
  });
  document.querySelectorAll('[data-v]').forEach(el=>{ const i=el.dataset.v, v=vals[i]; el.textContent=v===''?'--':ev.items[i].type==='bit'?(v==='1'?'ON':'OFF'):v; });
}
function stopPlay(){ const R=S.replay; if(!R) return; clearInterval(R.timer); R.timer=null; const b=$('#play'); if(b) b.textContent='▶ 播放'; }
function togglePlay(){
  const R=S.replay; if(R.timer) return stopPlay();
  if(R.now>=R.b-0.05) seek(R.a);
  $('#play').textContent='⏸ 暫停';
  let t=R.now, at=performance.now();
  R.timer=setInterval(()=>{ const n=performance.now(); t+=(n-at)/1000*R.speed; at=n; seek(t); if(t>=R.b) stopPlay(); },100);
}
let drag=null;
function dragTo(e){
  const R=S.replay; if(!R) return;
  seek(R.zoom ? drag.t-(e.clientX-drag.x)/drag.box.width*2*R.zoom : R.a+(e.clientX-drag.box.left)/drag.box.width*(R.b-R.a));
}
document.addEventListener('pointerdown', e=>{ const w=e.target.closest&&e.target.closest('.wave'); if(!w||!S.replay) return; e.preventDefault(); stopPlay();
  drag={box:w.getBoundingClientRect(), x:e.clientX, t:S.replay.now}; if(!S.replay.zoom) dragTo(e); });
document.addEventListener('pointermove', e=>{ if(drag) dragTo(e); });
['pointerup','pointercancel'].forEach(t=>addEventListener(t, ()=>drag=null));
