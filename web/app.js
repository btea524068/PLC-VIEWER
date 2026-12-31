'use strict';
const $ = s => document.querySelector(s);
const S = { state:null, project:null, tab:'io', ioPage:null, manPage:null, plcFilter:'', force:false,
  values:{}, plcs:{}, alarms:{}, online:true, lastOk:Date.now(), history:[], holds:new Map(), highlight:null };
const TYPES = {bit:'位', u16:'無符號16位', i16:'有符號16位', u32:'無符號32位', i32:'有符號32位', f32:'單精度實數', f64:'雙精度實數'};
const uid = () => Math.random().toString(16).slice(2,10) + Date.now().toString(16).slice(-6);
const clone = o => JSON.parse(JSON.stringify(o));

// h('div', {class:'x', onclick:fn}, child, ...): all text goes through textContent
function h(tag, attrs, ...kids){
  const el = document.createElement(tag);
  for(const [k,v] of Object.entries(attrs||{})){
    if(k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if(k==='value') el._value = v;
    else if(v!==false && v!=null) el.setAttribute(k, v===true?'':v);
  }
  el.append(...kids.flat(9).filter(x=>x!=null && x!==false));
  if(el._value!==undefined) el.value = el._value;
  return el;
}
const opts = (list, sel) => list.map(([v,t]) => h('option', {value:v, selected:v===sel}, t));

function toast(msg, bad){
  const t=$('#toast'); t.textContent=msg; t.className=bad?'bad':''; t.style.display='block';
  clearTimeout(toast.t); toast.t=setTimeout(()=>t.style.display='none', bad?5000:2500);
}
async function api(url, body, extra){
  const o = body===undefined ? {} : {method:'POST', headers:{'X-App':'plcmonitor','Content-Type':'application/json'}, body:JSON.stringify(body)};
  if(body instanceof FormData){ o.body=body; delete o.headers['Content-Type']; }
  let r;
  try{ r = await fetch(url, Object.assign(o, extra||{})); }
  catch(e){ throw new Error('與監控程式的連線中斷'); }
  if(!r.ok){ let m='操作失敗'; try{ m=(await r.json()).error }catch(e){} throw new Error(m); }
  return (r.headers.get('Content-Type')||'').includes('json') ? r.json() : r.blob();
}
const act = p => p.catch(e => toast(e.message, true));

function setState(st){
  if(S.project && S.project.id!==st.project.id){ S.ioPage=S.manPage=null; S.plcFilter=''; S.values={}; S.history=[]; S.force=false; S.replay=null; }
  S.state=st; S.project=st.project; $('#ver').textContent='v'+st.version;
  render();
}
async function reload(){ setState(await api('/api/state')); }
// save a changed copy of the current project; throws with the server's reason
async function save(change){
  const p = clone(S.project);
  change(p);
  try{ setState(await api('/api/project/save', p)); }
  catch(e){ if(/另一台|切換/.test(e.message)) await reload(); throw e; }
}
const plcById = id => S.project.plcs.find(p=>p.id===id);
const plcName = id => (plcById(id)||{}).name || '?';
const plcOk = id => S.online && !!(S.plcs[id]||{}).ok;
const itemKey = (plc,dev,type,format) => [plc,dev,type,format||''].join('|');

// ---------- momentary buttons ----------
function holdButton(label, cls, plc, dev, title){
  return h('button', {type:'button', class:'hold '+cls, 'data-hold':'1', 'data-plc':plc, 'data-dev':dev, 'aria-label':title, title,
    disabled: !dev || !plcOk(plc), 'data-need':dev?plc:''}, label);
}
function press(el, pointer){
  if(el.disabled || S.holds.has(pointer)) return;
  const id=uid(), rec={id, el, plc:el.dataset.plc, dev:el.dataset.dev};
  S.holds.set(pointer, rec); el.classList.add('pressed');
  rec.sent = api('/api/hold', {plc:rec.plc, dev:rec.dev, id, down:true})
    .then(()=>{ if(S.holds.get(pointer)===rec) el.classList.add('live'); })
    .catch(e=>{ release(pointer); toast(e.message, true); });
}
function release(pointer){
  const rec=S.holds.get(pointer); if(!rec) return;
  S.holds.delete(pointer); rec.el.classList.remove('pressed','live');
  api('/api/hold', {plc:rec.plc, dev:rec.dev, id:rec.id, down:false}, {keepalive:true}).catch(()=>{});
}
const releaseAll = () => [...S.holds.keys()].forEach(release);
document.addEventListener('pointerdown', e=>{
  const el=e.target.closest('[data-hold]'); if(!el || e.button>0) return;
  e.preventDefault(); try{ el.setPointerCapture(e.pointerId) }catch(_){}
  press(el, e.pointerId);
});
['pointerup','pointercancel','lostpointercapture'].forEach(t=>document.addEventListener(t, e=>release(e.pointerId), true));
document.addEventListener('contextmenu', e=>{ if(e.target.closest('[data-hold]')) e.preventDefault(); });
document.addEventListener('keydown', e=>{ const el=e.target.closest&&e.target.closest('[data-hold]'); if(el && (e.key===' '||e.key==='Enter') && !e.repeat){ e.preventDefault(); press(el,'key'); }});
document.addEventListener('keyup', e=>{ if(e.key===' '||e.key==='Enter') release('key'); });
document.addEventListener('visibilitychange', ()=>{ if(document.hidden) releaseAll(); });
window.addEventListener('pagehide', releaseAll);
window.addEventListener('blur', releaseAll);

// ---------- live data ----------
function watchItems(){
  const seen = {};
  document.querySelectorAll('#page [data-item]').forEach(el=>{ seen[el.dataset.item]=1; });
  return Object.keys(seen).map(k=>{ const [plc,dev,type,format]=k.split('|'); return {plc,dev,type,format}; });
}
async function poll(){
  try{
    const c = new AbortController(), t=setTimeout(()=>c.abort(), 1200);
    const r = await api('/api/poll', {items:watchItems(), holds:[...S.holds.values()].map(x=>x.id)}, {signal:c.signal});
    clearTimeout(t);
    const wasOff = !S.online; S.online=true; S.lastOk=Date.now();
    S.values=r.values; S.plcs=r.plcs; S.alarms=r.alarms;
    if(!S.state || wasOff || r.active!==S.project.id || r.rev!==S.project.rev || r.projects!==S.state.projects.length){
      if(!document.querySelector('dialog')) await reload();
    }
    update();
  }catch(e){ }
  setTimeout(poll, 250);
}
setInterval(()=>{ // server lost?
  if(S.online && Date.now()-S.lastOk>1500){ S.online=false; releaseAll(); if(navigator.vibrate) navigator.vibrate([300,100,300]); update(); }
}, 250);

function update(){
  if(!S.project) return;
  document.body.classList.toggle('offline', !S.online);
  const banners=[];
  if(!S.online) banners.push('⚠ 連線途中斷線：與監控程式（電腦）的連線中斷，畫面數值已停止更新，按鈕已放開');
  else S.project.plcs.forEach(p=>{ const s=S.plcs[p.id]; if(s && !s.ok && s.err!=='連線中') banners.push('⚠ '+p.name+(s.everOk?' 連線途中斷線':' 未連線')+'：'+s.err); });
  const bk=banners.join('\n'), box=$('#banners');
  if(box.dataset.k!==bk){ box.dataset.k=bk; box.replaceChildren(...banners.map(b=>h('div',{class:'banner'},b))); }
  const ck=S.project.plcs.map(p=>p.id+p.name+p.model+plcOk(p.id)).join();
  const chips=$('#chips');
  if(chips.dataset.k!==ck){ chips.dataset.k=ck; chips.replaceChildren(...S.project.plcs.map(p=>h('span',{class:'chip'+(plcOk(p.id)?'':' bad')}, (plcOk(p.id)?'● ':'✕ ')+p.name, h('span',{class:'model'},' '+p.model), '　'+(plcOk(p.id)?'已連線':'斷線')))); }
  document.querySelectorAll('#page [data-item]').forEach(el=>{
    const v=S.values[el.dataset.item], [plc,,type]=el.dataset.item.split('|'), live=plcOk(plc)&&v&&!v.err;
    if(type==='bit'){
      el.classList.toggle('on', !!(live&&v.on)); el.classList.toggle('stale', !live);
      const l=el.querySelector('.lamp'); if(l) l.textContent = live ? (v.on?'ON':'OFF') : (v&&v.err?'錯誤':'--');
    } else el.textContent = live ? v.v : (v&&v.err?'錯誤':'--');
    el.title = v&&v.err ? v.err : '';
  });
  document.querySelectorAll('#page [data-need]').forEach(el=>{ if(el.dataset.need) el.disabled = !plcOk(el.dataset.need); });
  const n=Object.keys(S.alarms).length, tab=$('#tabs [data-tab=alm]');
  if(tab){ tab.textContent='異常畫面'+(n?' ('+n+')':''); tab.dataset.short='異常'+(n?' '+n:''); tab.classList.toggle('alarm', n>0); }
  if(S.tab==='line') markParts($('#page'));
  if(S.tab==='rec' && !S.replay && Date.now()-eventsAt>2000) loadEvents();
  if(S.tab==='alm'){
    const k=JSON.stringify(S.alarms)+S.project.rev;
    if(k!==S.almKey){ S.almKey=k; drawActive(); loadHistory(); }
  }
}

// ---------- pages ----------
const TABS=[['io','IO 監控','IO'],['man','手動操作','手動'],['alm','異常畫面','異常'],['rec','異常記錄','記錄'],['line','機台總覽','總覽'],['custom','自訂畫面','自訂'],['set','設定','設定']];
function render(){
  releaseAll();
  const sel=$('#projSel');
  sel.replaceChildren(...opts(S.state.projects.map(p=>[p.id,p.name]), S.project.id)); sel.value=S.project.id;
  $('#tabs').replaceChildren(...TABS.map(([k,n,s])=>h('button',{'data-tab':k, 'data-short':s, class:k===S.tab?'on':'', onclick:()=>{ if(k==='rec'){ stopPlay(); S.replay=null; } S.tab=k; render();}}, n)));
  S.almKey=null;
  const page=$('#page'); const y=window.scrollY;
  page.replaceChildren(...[{io:ioView, man:manView, alm:almView, rec:recView, line:lineView, custom:customView, set:setView}[S.tab]()].flat(9).filter(x=>x));
  window.scrollTo(0,y);
  update();
  page.querySelectorAll('.quick').forEach(q=>{ const b=q.querySelector('button.on'); if(b) q.scrollLeft=b.offsetLeft-q.offsetLeft-60; });
  if(S.highlight){ const el=page.querySelector('[data-id="'+S.highlight+'"]'); if(el){ el.classList.add('flash'); el.scrollIntoView({block:'center'}); } S.highlight=null; }
}
const needPLC = () => S.project.plcs.length ? null : h('div',{class:'empty'}, h('p',{},'還沒有設定 PLC。'), h('button',{class:'primary', onclick:()=>plcDialog()},'＋ 新增 PLC'));

function ioView(){
  if(needPLC()) return needPLC();
  const pages=S.project.ioPages.filter(g=>!S.plcFilter || g.points.some(p=>p.plc===S.plcFilter));
  let page=pages.find(g=>g.id===S.ioPage) || pages[0]; S.ioPage=page&&page.id;
  const idx=pages.indexOf(page), go=i=>{ if(pages[i]){ S.ioPage=pages[i].id; render(); } };
  const tools=h('div',{class:'tools'},
    h('label',{},'PLC ', h('select',{id:'plcFilter', onchange:e=>{S.plcFilter=e.target.value; S.ioPage=null; render();}}, opts([['','全部'], ...S.project.plcs.map(p=>[p.id,p.name])], S.plcFilter))),
    h('button',{onclick:()=>batchIODialog()},'＋ 批量新增'),
    h('button',{onclick:()=>importDialog('io')},'匯入 Excel'),
    h('button',{onclick:()=>editIODialog()},'＋ 空白頁'),
    page && h('button',{onclick:()=>editIODialog(page.id)},'✎ 編輯本頁'),
    h('button',{class:'end '+(S.force?'force-on':'force-off'), onclick:()=>{S.force=!S.force; render();}}, S.force?'隱藏強制按鈕':'顯示強制按鈕'));
  if(!page) return [tools, h('div',{class:'empty'},'還沒有 IO 頁面，請按「批量新增」或「匯入 Excel」。')];
  const quick=h('div',{class:'quick'}, h('b',{},'快速切換'),
    h('button',{'aria-label':'上一頁', disabled:idx<=0, onclick:()=>go(idx-1)},'‹'),
    pages.map(g=>h('button',{class:g.id===page.id?'on':'', onclick:()=>{S.ioPage=g.id; render();}}, g.name)),
    h('button',{'aria-label':'下一頁', disabled:idx>=pages.length-1, onclick:()=>go(idx+1)},'›'));
  const multi=S.project.plcs.length>1;
  const groups=[0,16].map(s=>{
    const list=page.points.slice(s,s+16); if(!list.length) return h('div',{});
    const d=list[0].dev, kind=/^(X|RX)/.test(d)?['輸入','']:/^(Y|RY)/.test(d)?['輸出','out']:['軟元件','other'];
    return h('section',{class:'group'}, h('h2',{class:kind[1]}, kind[0]+' '+d+' ～ '+list[list.length-1].dev),
      list.map(pt=>h('div',{class:'pt', 'data-item':itemKey(pt.plc,pt.dev,'bit'), 'data-id':pt.id},
        h('span',{class:'lamp'},'--'),
        h('span',{class:'addr'}, pt.dev, multi&&h('small',{},plcName(pt.plc))),
        h('span',{class:'name'}, pt.name),
        S.force && h('button',{'data-need':pt.plc, onclick:()=>act(api('/api/toggle',{plc:pt.plc,dev:pt.dev}))},'強制切換'))));
  });
  return [tools, quick, page.points.length ? h('div',{class:'groups'},groups) : h('div',{class:'empty'},'這一頁是空的，按「編輯本頁」新增點位。')];
}

function manView(){
  if(needPLC()) return needPLC();
  const pages=S.project.manual;
  const page=pages.find(g=>g.id===S.manPage)||pages[0]; S.manPage=page&&page.id;
  const tabs=h('div',{class:'quick'}, pages.map(g=>h('button',{class:g===page?'on':'', onclick:()=>{S.manPage=g.id; render();}}, g.name)),
    h('button',{onclick:()=>manPageDialog()},'＋ 新增頁面'));
  if(!page) return [tabs, h('div',{class:'empty'},'先新增一個頁面（名稱自己取），再加要控制的項目。')];
  const tools=h('div',{class:'tools'},
    h('button',{onclick:()=>rowDialog(page.id)},'＋ 新增一列'),
    h('button',{onclick:()=>batchRowDialog(page.id)},'＋ 批量新增'),
    h('button',{onclick:()=>importDialog('man')},'匯入 Excel'),
    h('button',{onclick:()=>manPageDialog(page.id)},'✎ 頁面改名／排序／刪除'));
  const library=S.project.names.filter(n=>n.name);
  const rows=page.rows.map((r,i)=>{
    const sel=h('select',{'aria-label':'名稱', onchange:e=>{ const n=library[e.target.value]; if(n) act(save(p=>Object.assign(p.manual.find(g=>g.id===page.id).rows[i], fromName(n)))); }},
      h('option',{value:''}, r.name), library.map((n,j)=>h('option',{value:j}, n.name+'（'+(n.dev||n.plus)+'）')));
    const info=[plcName(r.plc), r.plus&&'＋'+r.plus, r.minus&&'－'+r.minus, r.dev].filter(Boolean).join('　');
    return h('div',{class:'mrow', 'data-id':r.id}, sel, h('span',{class:'info'},info),
      r.dev ? h('button',{class:'val', title:'點一下修改數值', 'data-need':r.plc, onclick:()=>valueDialog(r)}, h('span',{'data-item':itemKey(r.plc,r.dev,r.type,r.format)},'--'))
            : h('span',{class:'val'}),
      h('button',{'aria-label':'編輯 '+r.name, onclick:()=>rowDialog(page.id, r.id)},'✎'),
      h('span',{class:'pm'}, holdButton('+','plus',r.plc,r.plus,r.name+' ＋'), holdButton('−','minus',r.plc,r.minus,r.name+' －')));
  });
  return [tabs, tools, rows.length?rows:h('div',{class:'empty'},'這一頁還沒有項目。')];
}
const fromName = n => { const plc=(S.project.plcs.find(p=>p.name===n.plc)||{}).id; const o={name:n.name, plus:n.plus||'', minus:n.minus||'', dev:n.type&&n.type!=='bit'?n.dev:'', type:n.type&&n.type!=='bit'?n.type:'u16', format:n.format||''}; if(plc) o.plc=plc; return o; };

function almView(){
  if(needPLC()) return needPLC();
  return [
    h('div',{class:'tools'},
      h('b',{id:'almCount', style:'font-size:18px'}),
      h('button',{onclick:()=>importDialog('alarm')},'匯入異常表'),
      h('button',{onclick:()=>alarmListDialog()},'✎ 異常清單（'+S.project.alarms.length+' 筆）'),
      h('button',{onclick:()=>resetDialog()},'✎ 復歸按鈕設定'),
      h('span',{class:'end quick', style:'margin-bottom:0'}, S.project.resets.map(r=>holdButton(r.name+' '+r.dev,'reset',r.plc,r.dev,r.name)))),
    h('div',{id:'active'}),
    h('div',{class:'card'}, h('div',{class:'tools'}, h('h2',{style:'margin:0'},'歷史訊息'),
      h('button',{class:'danger end', onclick:()=>confirmDialog('清除所有歷史訊息？清除後無法復原。', async()=>{ await api('/api/history/clear',{}); await loadHistory(); })},'清除所有歷史')),
      h('div',{class:'scroll', id:'history'})),
  ];
}
const fmtTime = ms => { const d=new Date(ms), z=n=>String(n).padStart(2,'0'); return d.getFullYear()+'/'+z(d.getMonth()+1)+'/'+z(d.getDate())+' '+z(d.getHours())+':'+z(d.getMinutes())+':'+z(d.getSeconds()); };
function drawActive(){
  const box=$('#active'); if(!box) return;
  const list=S.project.alarms.filter(a=>S.alarms[a.id]).sort((a,b)=>a.seq-b.seq);
  $('#almCount').textContent='目前異常 '+list.length+' 筆';
  box.replaceChildren(...(list.length ? list.map(a=>h('div',{class:'alm','data-id':a.id}, h('b',{class:'tag'},'⚠ 異常'), h('span',{},a.seq),
      h('span',{class:'addr'},plcName(a.plc)+' '+a.dev), h('span',{class:'name'},a.name), h('span',{},fmtTime(S.alarms[a.id]))))
    : [h('div',{class:'empty', style:'margin-bottom:14px'}, S.project.plcs.every(p=>plcOk(p.id))?'目前沒有異常':'有 PLC 未連線，無法確認異常狀態')]));
}
async function loadHistory(){
  try{ S.history=await api('/api/history'); }catch(e){ return; }
  const box=$('#history'); if(!box) return;
  const list=S.history.slice(-200).reverse();
  box.replaceChildren(...[list.length ? h('table',{class:'resp'}, h('tr',{}, ['發生時間','解除時間','序','PLC','軟元件','名稱'].map(t=>h('th',{},t))),
    list.map(r=>h('tr',{}, [fmtTime(r.on), r.off?fmtTime(r.off):'未解除', r.seq, r.plc, r.dev, r.name].map((t,i)=>h('td',{'data-label':['發生時間','解除時間','序','PLC','軟元件','名稱'][i]},t)))))
    : h('p',{},'沒有歷史訊息'), S.history.length>200 && h('p',{},'共 '+S.history.length+' 筆，畫面顯示最新 200 筆')].filter(x=>x));
}

function customView(){
  return h('div',{class:'empty'}, h('p',{class:'notyet'},'🚧 此功能還沒做（第二版）'),
    h('p',{},'之後可以自己拖拉「數值、按鈕、指示燈、文字」排出想要的畫面。'),
    h('p',{},'目前要用按鈕和數值，請到「手動操作」分頁建立頁面。'));
}

function setView(){
  const net=h('div',{},'讀取中…');
  api('/api/net').then(list=>net.replaceChildren(...(list.length?list.map(x=>{
    const q=qrcode(0,'M'); q.addData(x.url); q.make();
    const d=h('div',{class:'qr'}); d.innerHTML=q.createSvgTag({scalable:true}); d.append(h('div',{},x.url)); return d;
  }):[h('p',{},'這台電腦目前沒有區域網路位址')]))).catch(()=>{});
  return [
    h('div',{class:'card'}, h('h2',{},'PLC 連線'), h('div',{class:'scroll'}, h('table',{class:'resp'},
      h('tr',{}, ['名稱','機型','IP','埠號','協定','網路種類','狀態',''].map(t=>h('th',{},t))),
      S.project.plcs.map(p=>h('tr',{}, [p.name,p.model,p.ip,p.port,p.proto.toUpperCase(),p.remote.type||'—'].map((t,i)=>h('td',{'data-label':['名稱','機型','IP','埠號','協定','網路種類'][i]},t)),
        h('td',{'data-plcstate':p.id, 'data-label':'狀態'}, plcOk(p.id)?'已連線':'斷線'),
        h('td',{}, h('button',{onclick:()=>plcDialog(p.id)},'編輯'),' ', h('button',{class:'danger', onclick:()=>deletePLC(p.id)},'刪除')))))),
      h('button',{class:'primary', onclick:()=>plcDialog()},'＋ 新增 PLC')),
    h('div',{class:'card'}, h('h2',{},'手機／其他電腦連線（同一個區域網路）'), net),
    h('div',{class:'card'}, h('h2',{},'Excel'), h('div',{class:'tools'},
      h('button',{onclick:()=>downloadTemplate()},'下載 Excel 範本'),
      h('button',{onclick:()=>exportNames()},'匯出目前清單（Excel）'),
      h('button',{onclick:()=>importDialog('names')},'匯入 Excel／文字'))),
    h('div',{class:'card'}, h('h2',{},'專案（系統）'), h('button',{onclick:()=>projectDialog()},'專案管理')),
    S.state.poweroff && h('div',{class:'card'}, h('h2',{},'關機'), h('button',{class:'danger', id:'poweroff', onclick:()=>confirmDialog('把樹莓派安全關機？等綠燈不閃了再拔電。', async()=>{ releaseAll(); await api('/api/poweroff',{}); toast('正在關機'); })},'安全關機'), h('p',{},'拔電源前請先按這裡，避免記憶卡損壞。')),
    !S.state.poweroff && h('div',{class:'card'}, h('h2',{},'程式'), h('button',{class:'danger', onclick:()=>confirmDialog('結束監控程式？所有裝置都會斷線。', async()=>{ await api('/api/quit',{}); toast('程式已結束'); })},'結束程式'),
      h('p',{},'只能在執行 exe 的那台電腦上按。')),
  ];
}

// ---------- search ----------
function score(text, q){
  text=text.toLowerCase().replace(/\s/g,'');
  const i=text.indexOf(q); if(i>=0) return 1000-i;
  let p=0, gaps=0;
  for(const c of q){ const j=text.indexOf(c,p); if(j<0) return 0; gaps+=j-p; p=j+1; }
  return Math.max(1, 500-gaps);
}
function searchAll(q){
  const P=S.project, out=[];
  const add=(text,label,go)=>{ const s=Math.max(...text.map(t=>score(t,q))); if(s) out.push({s,label,go}); };
  P.ioPages.forEach(g=>g.points.forEach(p=>add([p.name,p.dev], 'IO｜'+g.name+'｜'+p.dev+'　'+p.name, ()=>{S.tab='io'; S.plcFilter=''; S.ioPage=g.id; S.highlight=p.id;})));
  P.manual.forEach(g=>g.rows.forEach(r=>add([r.name,r.plus,r.minus,r.dev].filter(Boolean), '手動｜'+g.name+'｜'+r.name, ()=>{S.tab='man'; S.manPage=g.id; S.highlight=r.id;})));
  P.alarms.forEach(a=>add([a.name,a.dev], '異常｜'+a.seq+'　'+a.dev+'　'+a.name, ()=>{S.tab='alm'; S.highlight=a.id; alarmListDialog(a.id);}));
  return out.sort((a,b)=>b.s-a.s).slice(0,30);
}
function showResults(){
  const q=$('#search').value.toLowerCase().replace(/\s/g,''), box=$('#results');
  if(!q){ box.hidden=true; return; }
  const list=searchAll(q);
  box.replaceChildren(...(list.length?list.map(r=>h('button',{onclick:()=>{ box.hidden=true; $('#search').value=''; const go=r.go; S.highlight=null; go(); if(!document.querySelector('dialog')) render(); }}, r.label)):[h('button',{disabled:true},'找不到')]));
  box.hidden=false;
}
$('#search').addEventListener('input', showResults);
$('#search').addEventListener('focus', showResults);
$('#search').addEventListener('keydown', e=>{ if(e.key==='Enter'){ const b=$('#results button'); if(b) b.click(); } if(e.key==='Escape') $('#results').hidden=true; });
document.addEventListener('click', e=>{ if(!e.target.closest('#searchBox')) $('#results').hidden=true; });
$('#projSel').addEventListener('change', e=>{ releaseAll(); act(api('/api/projects',{op:'switch', id:e.target.value}).then(setState)); });
$('#projBtn').addEventListener('click', ()=>projectDialog());
setInterval(()=>{ const d=new Date(), z=n=>String(n).padStart(2,'0');
  $('#time').textContent=z(d.getHours())+':'+z(d.getMinutes())+':'+z(d.getSeconds());
  $('#date').textContent=d.getFullYear()+'/'+z(d.getMonth()+1)+'/'+z(d.getDate())+'（'+'日一二三四五六'[d.getDay()]+'）';
  document.querySelectorAll('[data-plcstate]').forEach(el=>el.textContent=plcOk(el.dataset.plcstate)?'已連線':'斷線');
}, 250);
window.addEventListener('load', async()=>{ try{ await reload(); }catch(e){ toast(e.message,true); } poll(); });
