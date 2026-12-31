'use strict';
// generic modal: body is a node list; onOk may throw to keep the dialog open
function modal(title, body, onOk, okLabel, extra){
  releaseAll();
  const err=h('div',{class:'err'});
  const ok=onOk && h('button',{type:'submit', class:'primary'}, okLabel||'儲存');
  const d=h('dialog',{});
  const form=h('form',{novalidate:true, onsubmit:async e=>{ e.preventDefault(); if(!ok) return; ok.disabled=true; err.textContent='';
      try{ if(await onOk()!==false) close(); }catch(x){ err.textContent=x.message; } ok.disabled=false; }},
    h('h2',{},title), h('div',{class:'body'},body), err,
    h('div',{class:'foot'}, extra, h('button',{type:'button', onclick:()=>close()}, onOk?'取消':'關閉'), ok));
  const close=()=>{ d.close(); d.remove(); };
  d.addEventListener('cancel', e=>{ e.preventDefault(); close(); });
  d.append(form); document.body.append(d); d.showModal();
  return {close, err};
}
const confirmDialog = (msg, fn) => modal('確認', h('p',{},msg), fn, '確定');
const field = (label, el) => h('label',{}, label, el);
const input = (v, attrs) => h('input', Object.assign({value:v==null?'':v, autocomplete:'off'}, attrs||{}));
const select = (list, v, attrs) => h('select', Object.assign({value:v}, attrs||{}), opts(list, v));
const plcSelect = (v, attrs) => select(S.project.plcs.map(p=>[p.id,p.name]), v||S.project.plcs[0].id, attrs);
const typeSelect = (v, attrs) => select(Object.entries(TYPES).filter(t=>t[0]!=='bit'), v||'u16', attrs);
const up = el => el.value.trim().toUpperCase();
const move = (list, i, d) => { const j=i+d; if(j>=0 && j<list.length) [list[i],list[j]]=[list[j],list[i]]; };
function findName(plc, dev){ const n=plcName(plc); const e=S.project.names.find(x=>x.plc===n && x.dev===dev); return e?e.name:''; }

function plcDialog(id){
  const p=id?plcById(id):{name:'PLC'+(S.project.plcs.length+1), model:'FX5', ip:'192.168.3.250', port:5000, proto:'tcp', remote:{type:'',rx:'',ry:''}};
  const f={name:input(p.name), model:select([['FX5','iQ-F（FX5U 等）'],['iQ-R','iQ-R（R08EN 等）']], p.model), ip:input(p.ip), port:input(p.port,{type:'number'}),
    proto:select([['tcp','TCP'],['udp','UDP']], p.proto), type:select([['','不使用'],['CC-Link IE Field','CC-Link IE Field（IEF）'],['IEF Basic','CC-Link IEF Basic'],['CC-Link IE TSN','CC-Link IE TSN'],['EtherCAT','EtherCAT'],['自訂','自訂']], p.remote.type),
    rx:input(p.remote.rx,{placeholder:'例 X1000 或 M1000'}), ry:input(p.remote.ry,{placeholder:'例 Y1000 或 M1500'})};
  modal(id?'編輯 PLC':'新增 PLC', [
    h('div',{class:'fields'}, field('名稱',f.name), field('機型',f.model), field('IP 位址',f.ip), field('埠號（SLMP 連接的本站埠號）',f.port), field('協定',f.proto),
      field('遠端 IO 網路種類',f.type), field('RX0 對應到哪個軟元件',f.rx), field('RY0 對應到哪個軟元件',f.ry)),
    h('p',{},'RX／RY：填 GX Works3 網路「更新設定」裡，RX、RY 實際更新到的起始軟元件。填了就可以直接用 RX0、RY1F 這種位址。'),
    h('p',{},'PLC 端（GX Works3）：模組參數 → 乙太網路埠 → 基本設定 → 對象設備連接配置設定，拖入「SLMP 連接設備」，通訊資料碼選「二進位」。')],
  ()=>save(pr=>{ const v={id:id||uid(), name:f.name.value.trim(), model:f.model.value, ip:f.ip.value.trim(), port:Number(f.port.value), proto:f.proto.value, remote:{type:f.type.value, rx:up(f.rx), ry:up(f.ry)}};
    const i=pr.plcs.findIndex(x=>x.id===v.id); if(i<0){ const first=!pr.plcs.length && !pr.rec.length; pr.plcs.push(v); if(first) pr.rec=sampleItems(v.id); } else pr.plcs[i]=v; }));
}
function deletePLC(id){
  confirmDialog('刪除 PLC「'+plcName(id)+'」？使用它的 IO 點、手動項目、異常、復歸按鈕也會一起移除。', ()=>save(p=>{
    p.plcs=p.plcs.filter(x=>x.id!==id);
    p.ioPages.forEach(g=>g.points=g.points.filter(x=>x.plc!==id)); p.ioPages=p.ioPages.filter(g=>g.points.length);
    p.manual.forEach(g=>g.rows=g.rows.filter(x=>x.plc!==id));
    p.alarms=p.alarms.filter(x=>x.plc!==id); p.resets=p.resets.filter(x=>x.plc!==id); p.rec=p.rec.filter(x=>x.plc!==id);
  }));
}

function pagesOf(points){
  const out=[];
  for(let i=0;i<points.length;i+=32){ const c=points.slice(i,i+32); out.push({id:uid(), name:c[0].dev+'～'+c[c.length-1].dev, points:c}); }
  return out;
}
function batchIODialog(){
  const f={plc:plcSelect(S.plcFilter), start:input('X0'), count:input(32,{type:'number', min:1, max:2000}), prefix:input('',{placeholder:'空白＝用位址當頁名'})};
  modal('批量連續新增（每頁 32 點＝兩組 × 16）', [
    h('div',{class:'fields'}, field('PLC',f.plc), field('起始軟元件（X0、M100、D0.0、W10.0、RX0）',f.start), field('點數',f.count), field('頁面名稱開頭（選填）',f.prefix)),
    h('p',{},'名稱清單裡有同 PLC、同位址的名稱會自動帶入。')],
  async()=>{
    const list=await api('/api/seq',{plc:f.plc.value, start:up(f.start), count:Number(f.count.value)});
    const pages=pagesOf(list.map(dev=>({id:uid(), plc:f.plc.value, dev, name:findName(f.plc.value,dev)})));
    if(f.prefix.value.trim()) pages.forEach((g,i)=>g.name=f.prefix.value.trim()+(pages.length>1?' '+(i+1):''));
    await save(p=>p.ioPages.push(...pages));
    S.ioPage=pages[0].id; render();
  }, '新增');
}
function editIODialog(id){
  const g=id?clone(S.project.ioPages.find(x=>x.id===id)):{id:uid(), name:'新頁面', points:[]};
  const name=input(g.name), body=h('tbody',{});
  const draw=()=>body.replaceChildren(...g.points.map((p,i)=>h('tr',{},
    h('td',{}, plcSelect(p.plc,{'aria-label':'PLC', onchange:e=>p.plc=e.target.value})),
    h('td',{}, input(p.dev,{'aria-label':'軟元件', placeholder:'軟元件', oninput:e=>p.dev=up(e.target)})),
    h('td',{}, input(p.name,{'aria-label':'名稱', placeholder:'名稱', list:'names', oninput:e=>p.name=e.target.value})),
    h('td',{}, h('button',{type:'button','aria-label':'上移', onclick:()=>{move(g.points,i,-1);draw();}},'↑'), h('button',{type:'button','aria-label':'下移', onclick:()=>{move(g.points,i,1);draw();}},'↓'),
      h('button',{type:'button', class:'danger','aria-label':'刪除這點', onclick:()=>{g.points.splice(i,1);draw();}},'✕')))));
  draw();
  const addOne=()=>{ if(g.points.length>=32) return toast('一頁最多 32 點，請另開新頁',true); g.points.push({id:uid(), plc:(g.points.at(-1)||{}).plc||S.project.plcs[0].id, dev:'', name:''}); draw(); };
  const pageBtns = id ? [
    h('button',{type:'button', class:'danger', onclick:()=>confirmDialog('刪除整頁「'+g.name+'」？', async()=>{ await save(p=>p.ioPages=p.ioPages.filter(x=>x.id!==id)); m.close(); })},'刪除本頁'),
    ...[[-1,'頁面往前移'],[1,'頁面往後移']].map(([d,t])=>h('button',{type:'button', onclick:async()=>{ try{ await save(p=>move(p.ioPages, p.ioPages.findIndex(x=>x.id===id), d)); toast('已移動'); }catch(e){ toast(e.message,true); } }},t))] : null;
  const m=modal(id?'編輯 IO 頁':'新增 IO 頁', [
    h('div',{class:'fields'}, field('頁面名稱',name)), nameList(),
    h('div',{class:'edit'}, h('table',{}, h('thead',{}, h('tr',{}, ['PLC','軟元件','名稱',''].map(t=>h('th',{},t)))), body)),
    h('button',{type:'button', onclick:addOne},'＋ 新增一點')],
  async()=>{ const pts=g.points.filter(p=>p.dev); await save(p=>{ const v={id:g.id, name:name.value.trim()||'未命名', points:pts};
      const i=p.ioPages.findIndex(x=>x.id===g.id); if(i<0) p.ioPages.push(v); else p.ioPages[i]=v; }); S.ioPage=g.id; render(); }, '儲存', pageBtns);
}
const nameList = () => h('datalist',{id:'names'}, [...new Set(S.project.names.map(n=>n.name).filter(Boolean))].map(n=>h('option',{value:n})));

function manPageDialog(id){
  const g=id&&S.project.manual.find(x=>x.id===id);
  const name=input(g?g.name:'', {placeholder:'例：送紙部、開槽部'}), nid=id||uid();
  const extra = g ? [
    h('button',{type:'button', class:'danger', onclick:()=>confirmDialog('刪除頁面「'+g.name+'」和裡面的項目？', async()=>{ await save(p=>p.manual=p.manual.filter(x=>x.id!==id)); m.close(); })},'刪除頁面'),
    ...[[-1,'往前移'],[1,'往後移']].map(([d,t])=>h('button',{type:'button', onclick:async()=>{ try{ await save(p=>move(p.manual, p.manual.findIndex(x=>x.id===id), d)); toast('已移動'); }catch(e){ toast(e.message,true); } }},t))] : null;
  const m=modal(g?'頁面設定':'新增手動頁面', h('div',{class:'fields'}, field('頁面名稱',name)), async()=>{
    const n=name.value.trim(); if(!n) throw new Error('請輸入頁面名稱');
    await save(p=>{ const x=p.manual.find(x=>x.id===nid); if(x) x.name=n; else p.manual.push({id:nid, name:n, rows:[]}); });
    S.manPage=nid; render();
  }, '儲存', extra);
}
function rowDialog(pageId, rowId){
  const page=S.project.manual.find(x=>x.id===pageId);
  const r=rowId?page.rows.find(x=>x.id===rowId):{name:'', plc:(page.rows.at(-1)||{}).plc, plus:'', minus:'', dev:'', type:'u16', format:''};
  const f={name:input(r.name,{list:'names', placeholder:'自己輸入，或點兩下選匯入過的名稱'}), plc:plcSelect(r.plc), plus:input(r.plus,{placeholder:'例 M200'}), minus:input(r.minus,{placeholder:'例 M201'}),
    dev:input(r.dev,{placeholder:'例 D300，可空白'}), type:typeSelect(r.type), format:input(r.format,{placeholder:'例 4.2＝整數4位、小數2位'})};
  const lib=select([['','— 從匯入清單選 —'], ...S.project.names.map((n,i)=>[String(i), n.name+'（'+n.plc+' '+(n.dev||n.plus)+'）'])], '', {onchange:e=>{
    const n=S.project.names[e.target.value]; if(!n) return; const v=fromName(n); for(const k in v) if(f[k]) f[k].value=v[k]; }});
  const extra = rowId ? [
    h('button',{type:'button', class:'danger', onclick:async()=>{ try{ await save(p=>{ const g=p.manual.find(x=>x.id===pageId); g.rows=g.rows.filter(x=>x.id!==rowId); }); m.close(); }catch(e){ toast(e.message,true); } }},'刪除此列'),
    ...[[-1,'上移'],[1,'下移']].map(([d,t])=>h('button',{type:'button', onclick:async()=>{ try{ await save(p=>{ const g=p.manual.find(x=>x.id===pageId); move(g.rows, g.rows.findIndex(x=>x.id===rowId), d); }); toast('已移動'); }catch(e){ toast(e.message,true); } }},t))] : null;
  const m=modal(rowId?'編輯項目':'新增項目', [nameList(), h('div',{class:'fields'}, field('匯入清單',lib), field('名稱',f.name), field('PLC',f.plc), field('＋ 按鈕軟元件',f.plus), field('－ 按鈕軟元件',f.minus),
    field('數值軟元件',f.dev), field('數值類型',f.type), field('數值樣式',f.format))], async()=>{
    const v={id:rowId||uid(), name:f.name.value.trim(), plc:f.plc.value, plus:up(f.plus), minus:up(f.minus), dev:up(f.dev), type:f.type.value, format:f.format.value.trim()};
    if(!v.name) throw new Error('請輸入名稱');
    if(!v.plus && !v.minus && !v.dev) throw new Error('至少要設定一個軟元件');
    await save(p=>{ const g=p.manual.find(x=>x.id===pageId), i=g.rows.findIndex(x=>x.id===v.id); if(i<0) g.rows.push(v); else g.rows[i]=v; });
  }, '儲存', extra);
}
function batchRowDialog(pageId){
  const f={plc:plcSelect(), count:input(8,{type:'number', min:1, max:200}), name:input('項目'), plus:input('M200'), minus:input('M300'), dev:input('D300'), type:typeSelect('u16'), format:input('')};
  modal('批量新增手動項目', [h('div',{class:'fields'}, field('PLC',f.plc), field('幾列',f.count), field('名稱開頭（後面自動編號）',f.name), field('＋ 起始軟元件（可空白）',f.plus),
    field('－ 起始軟元件（可空白）',f.minus), field('數值起始軟元件（可空白）',f.dev), field('數值類型',f.type), field('數值樣式',f.format))], async()=>{
    const n=Number(f.count.value); if(!(n>=1&&n<=200)) throw new Error('列數須為 1～200');
    const size={u32:2,i32:2,f32:2,f64:4}[f.type.value]||1;
    const gen=async(el,c)=>up(el)?api('/api/seq',{plc:f.plc.value, start:up(el), count:c}):[];
    const plus=await gen(f.plus,n), minus=await gen(f.minus,n), dev=await gen(f.dev,n*size);
    if(!plus.length&&!minus.length&&!dev.length) throw new Error('至少要填一個起始軟元件');
    const rows=Array.from({length:n},(_,i)=>({id:uid(), name:findName(f.plc.value, plus[i]||dev[i*size])||f.name.value.trim()+' '+(i+1), plc:f.plc.value, plus:plus[i]||'', minus:minus[i]||'', dev:dev[i*size]||'', type:f.type.value, format:f.format.value.trim()}));
    await save(p=>p.manual.find(x=>x.id===pageId).rows.push(...rows));
  }, '新增');
}
function valueDialog(r){
  const cur=(S.values[itemKey(r.plc,r.dev,r.type,r.format)]||{}).v;
  const v=input(cur||'', {inputmode:'decimal'});
  modal('修改數值：'+r.name, [h('p',{},plcName(r.plc)+' '+r.dev+'　'+TYPES[r.type]+(r.format?'　樣式 '+r.format:'')), h('div',{class:'fields'}, field('新數值',v))],
    async()=>{ await api('/api/value',{plc:r.plc, dev:r.dev, type:r.type, format:r.format, value:v.value}); toast('已寫入'); }, '寫入');
  v.select();
}

function alarmListDialog(focusId){
  const list=clone(S.project.alarms), body=h('tbody',{});
  const draw=()=>body.replaceChildren(...list.map((a,i)=>h('tr',{'data-id':a.id, class:a.id===focusId?'flash':''},
    h('td',{style:'width:90px','data-label':'序'}, input(a.seq,{type:'number','aria-label':'序', oninput:e=>a.seq=Number(e.target.value)})),
    h('td',{}, plcSelect(a.plc,{'aria-label':'PLC', onchange:e=>a.plc=e.target.value})),
    h('td',{}, input(a.dev,{'aria-label':'軟元件', placeholder:'軟元件', oninput:e=>a.dev=up(e.target)})),
    h('td',{}, input(a.name,{'aria-label':'名稱', placeholder:'異常內容', oninput:e=>a.name=e.target.value})),
    h('td',{}, h('button',{type:'button', class:'danger','aria-label':'刪除', onclick:()=>{list.splice(i,1);draw();}},'✕')))));
  draw();
  const nextSeq=()=>list.reduce((m,a)=>Math.max(m,a.seq),0)+1;
  const addOne=async()=>{ const last=list.at(-1); let dev='';
    if(last&&last.dev) try{ dev=(await api('/api/seq',{plc:last.plc,start:last.dev,count:2}))[1]; }catch(e){}
    list.push({id:uid(), seq:nextSeq(), plc:last?last.plc:S.project.plcs[0].id, dev, name:''}); draw(); body.lastChild.scrollIntoView({block:'nearest'}); };
  const f={plc:plcSelect(), start:input('M1000'), count:input(16,{type:'number'}), name:input('異常')};
  modal('異常清單', [
    h('div',{class:'card'}, h('div',{class:'fields'}, field('PLC',f.plc), field('起始軟元件',f.start), field('連續幾筆',f.count), field('名稱開頭',f.name)),
      h('button',{type:'button', onclick:async()=>{ try{ const devs=await api('/api/seq',{plc:f.plc.value, start:up(f.start), count:Number(f.count.value)});
          devs.forEach(dev=>{ const seq=nextSeq(); list.push({id:uid(), seq, plc:f.plc.value, dev, name:findName(f.plc.value,dev)||f.name.value.trim()+' '+seq}); }); draw(); }catch(e){ toast(e.message,true); } }},'批量連號加入')),
    h('div',{class:'edit'}, h('table',{}, h('thead',{}, h('tr',{}, ['序','PLC','軟元件','異常內容',''].map(t=>h('th',{},t)))), body)),
    h('button',{type:'button', onclick:addOne},'＋ 新增一筆（不連續的位址直接改）'), ' ',
    h('button',{type:'button', class:'danger', onclick:()=>{list.length=0;draw();}},'全部移除')],
    ()=>save(p=>p.alarms=list.filter(a=>a.dev)));
  if(focusId){ const el=body.querySelector('[data-id="'+focusId+'"]'); if(el) el.scrollIntoView({block:'center'}); }
}
function resetDialog(){
  const list=clone(S.project.resets), body=h('tbody',{});
  const draw=()=>body.replaceChildren(...list.map((a,i)=>h('tr',{},
    h('td',{}, input(a.name,{'aria-label':'按鈕名稱', placeholder:'按鈕名稱', oninput:e=>a.name=e.target.value})),
    h('td',{}, plcSelect(a.plc,{'aria-label':'PLC', onchange:e=>a.plc=e.target.value})),
    h('td',{}, input(a.dev,{'aria-label':'軟元件', placeholder:'例 M100', oninput:e=>a.dev=up(e.target)})),
    h('td',{}, h('button',{type:'button', class:'danger','aria-label':'刪除', onclick:()=>{list.splice(i,1);draw();}},'✕')))));
  draw();
  modal('復歸按鈕（按住才 ON）', [h('div',{class:'edit'}, h('table',{}, h('thead',{}, h('tr',{}, ['按鈕名稱','PLC','軟元件',''].map(t=>h('th',{},t)))), body)),
    h('button',{type:'button', onclick:()=>{ list.push({id:uid(), name:'異常復歸', plc:S.project.plcs[0].id, dev:''}); draw(); }},'＋ 新增按鈕')],
    ()=>save(p=>p.resets=list.filter(a=>a.dev)));
}

// ---------- files ----------
function download(name, blob){
  const a=h('a',{href:URL.createObjectURL(blob), download:name}); document.body.append(a); a.click(); a.remove();
  setTimeout(()=>URL.revokeObjectURL(a.href), 5000);
}
async function xlsx(name, rows){ try{ download(name, await api('/api/xlsx', rows)); }catch(e){ toast(e.message,true); } }
function downloadTemplate(){
  const n=(S.project.plcs[0]||{}).name||'PLC1';
  const r=(seq,dev,name,format,type,plus,minus)=>({seq,plc:n,dev,name,format:format||'',type,plus:plus||'',minus:minus||''});
  xlsx('匯入範本.xlsx', [r(1,'X0','送紙原點','','bit'), r(2,'D100','生產速度','4.2','f32'), r(3,'D200','疊紙張數','5.0','u16'), r(4,'M1000','主馬達過載','','bit'), r(5,'D300','刀座寬度','4.1','i16','M200','M201')]);
}
function exportNames(){
  const rows=clone(S.project.names), have=new Set(rows.map(r=>r.plc+'|'+(r.dev||r.plus)));
  const add=(plc,dev,name,type,format,plus,minus)=>{ const k=plcName(plc)+'|'+(dev||plus); if(!have.has(k)&&(dev||plus)){ have.add(k); rows.push({plc:plcName(plc), dev, name, type, format, plus:plus||'', minus:minus||''}); } };
  S.project.ioPages.forEach(g=>g.points.forEach(p=>add(p.plc,p.dev,p.name,'bit','')));
  S.project.manual.forEach(g=>g.rows.forEach(r=>add(r.plc,r.dev,r.name,r.dev?r.type:'bit',r.format,r.plus,r.minus)));
  S.project.alarms.forEach(a=>add(a.plc,a.dev,a.name,'bit',''));
  rows.forEach((r,i)=>r.seq=i+1);
  xlsx(S.project.name+'_清單.xlsx', rows);
}
async function decodeText(file){
  const b=new Uint8Array(await file.arrayBuffer());
  if(b[0]===0xFF&&b[1]===0xFE) return new TextDecoder('utf-16le').decode(b);
  try{ return new TextDecoder('utf-8',{fatal:true}).decode(b); }catch(e){ return new TextDecoder('big5').decode(b); }
}
function importDialog(target){
  if(!S.project.plcs.length) return toast('請先新增 PLC', true);
  let rows=null;
  const file=h('input',{type:'file', accept:'.xlsx,.xlsm,.csv,.txt,.tsv'});
  const paste=h('textarea',{rows:5, style:'width:100%', placeholder:'也可以把 Excel 的儲存格（含標題列）直接貼在這裡'});
  const f={plc:plcSelect(), target:select([['names','只加到名稱清單（下拉選單用）'],['io','建立 IO 監控頁'],['man','加到手動操作頁'],['alarm','異常清單'],['rec','異常記錄的擷取項目']], target),
    mode:select([['append','附加在後面'],['replace','取代原有內容']], 'append'), page:input('匯入頁面')};
  const preview=h('div',{class:'scroll'});
  const pageField=field('手動頁面名稱',f.page), showPage=()=>pageField.style.display=f.target.value==='man'?'':'none';
  f.target.addEventListener('change', showPage); showPage();
  const reset=()=>{ rows=null; preview.replaceChildren(); };
  file.addEventListener('change', reset); paste.addEventListener('input', reset); f.plc.addEventListener('change', reset);
  const load=async()=>{
    const fd=new FormData(); fd.append('plc', f.plc.value);
    const x=file.files[0];
    if(x && /\.xls[xm]?$/i.test(x.name)) fd.append('file', x);
    else { const t=x?await decodeText(x):paste.value; if(!t.trim()) throw new Error('請選擇檔案或貼上文字'); fd.append('text', t); }
    rows=await api('/api/import', fd);
    const bad=rows.filter(r=>r.err).length;
    preview.replaceChildren(h('p',{}, h('b',{},'共 '+rows.length+' 列，可匯入 '+(rows.length-bad)+' 列'+(bad?'，有問題 '+bad+' 列（紅色，會略過）':''))),
      h('table',{}, h('tr',{}, ['列','PLC','軟元件','名稱','樣式','類型','＋','－','部位','問題'].map(t=>h('th',{},t))),
        rows.slice(0,300).map(r=>h('tr',{class:r.err?'bad':''}, [r.line,r.plc,r.dev,r.name,r.format,TYPES[r.type]||'',r.plus,r.minus,r.part,r.err].map(t=>h('td',{},t))))));
  };
  const m=modal('匯入 Excel／文字', [
    h('p',{},'欄位：序、PLC、軟元件位址、名稱、樣式、類型（手動頁可再加 ＋軟元件、－軟元件）。PLC 欄空白時用下面選的 PLC。'),
    h('div',{class:'fields'}, field('檔案（.xlsx／.csv／.txt）',file), field('預設 PLC',f.plc), field('匯入到',f.target), field('方式',f.mode), pageField),
    paste, h('button',{type:'button', onclick:async()=>{ try{ await load(); m.err.textContent=''; }catch(e){ m.err.textContent=e.message; } }},'預覽'), preview],
  async()=>{
    if(!rows){ await load(); toast('請確認預覽內容後，再按一次「匯入」'); return false; }
    const note=await applyImport(rows.filter(r=>!r.err), f.target.value, f.mode.value==='replace', f.page.value.trim()||'匯入頁面');
    toast(note);
  }, '匯入');
}
async function applyImport(rows, target, replace, pageName){
  if(!rows.length) throw new Error('沒有可匯入的資料');
  let used=0, pageId=null;
  await save(p=>{
    if(target==='names'&&replace) p.names=[];
    rows.forEach(r=>{ const e={seq:r.seq, plc:r.plc, dev:r.dev, name:r.name, format:r.format, type:r.type, plus:r.plus, minus:r.minus};
      const i=p.names.findIndex(x=>x.plc===e.plc&&x.dev===e.dev&&x.plus===e.plus); if(i<0) p.names.push(e); else p.names[i]=e; });
    if(target==='names') used=rows.length;
    if(target==='io'){
      const pts=rows.filter(r=>r.type==='bit'&&r.dev).map(r=>({id:uid(), plc:r.plcId, dev:r.dev, name:r.name})); used=pts.length;
      if(replace) p.ioPages=[];
      const pages=pagesOf(pts); p.ioPages.push(...pages); pageId=pages[0]&&pages[0].id;
    }
    if(target==='man'){
      const list=rows.filter(r=>r.plus||r.minus||r.type!=='bit').map(r=>({id:uid(), name:r.name, plc:r.plcId, plus:r.plus, minus:r.minus, dev:r.type!=='bit'?r.dev:'', type:r.type!=='bit'&&r.type?r.type:'u16', format:r.format})); used=list.length;
      let g=p.manual.find(x=>x.name===pageName); if(!g){ g={id:uid(), name:pageName, rows:[]}; p.manual.push(g); }
      if(replace) g.rows=[]; g.rows.push(...list); pageId=g.id;
    }
    if(target==='alarm'){
      const list=rows.filter(r=>r.type==='bit'&&r.dev).map(r=>({id:uid(), seq:r.seq, plc:r.plcId, dev:r.dev, name:r.name})); used=list.length;
      if(replace) p.alarms=[]; p.alarms.push(...list);
    }
    if(target==='rec'){
      const list=rows.filter(r=>r.dev).map(r=>({id:uid(), part:r.part||'其他', plc:r.plcId, dev:r.dev, name:r.name, type:r.type||'bit', format:r.format})); used=list.length;
      if(replace) p.rec=[]; p.rec.push(...list);
    }
    if(!used) throw new Error('這些資料沒有適合此目的地的列（IO／異常只收位元；手動頁要有數值或＋－軟元件）');
  });
  if(target==='io'){ S.tab='io'; S.plcFilter=''; S.ioPage=pageId; }
  if(target==='man'){ S.tab='man'; S.manPage=pageId; }
  if(target==='alarm') S.tab='alm';
  if(target==='rec'){ S.tab='rec'; S.replay=null; }
  render();
  return '已匯入 '+used+' 筆'+(used<rows.length?'，略過 '+(rows.length-used)+' 筆不適用的':'');
}

// ---------- projects ----------
function projectDialog(){
  const cur=S.project;
  const nameIn=input(cur.name);
  const run=async(body, msg)=>{ try{ releaseAll(); setState(await api('/api/projects', body)); m.close(); toast(msg); }catch(e){ m.err.textContent=e.message; } };
  const btn=(t,fn,cls)=>h('button',{type:'button', class:cls||'', onclick:fn},t);
  const m=modal('專案管理（每套系統一個專案）', [
    h('div',{class:'fields'}, field('切換專案', select(S.state.projects.map(p=>[p.id,p.name]), cur.id, {onchange:e=>run({op:'switch', id:e.target.value},'已切換')})), field('名稱', nameIn)),
    h('div',{class:'tools', style:'margin-top:12px'},
      btn('用此名稱新增空白專案', ()=>run({op:'new', name:nameIn.value===cur.name?'新專案':nameIn.value},'已新增'), 'primary'),
      btn('改名', ()=>run({op:'rename', id:cur.id, name:nameIn.value},'已改名')),
      btn('複製目前專案', ()=>run({op:'copy', id:cur.id, name:nameIn.value===cur.name?cur.name+' 複製':nameIn.value},'已複製')),
      btn('刪除目前專案', ()=>confirmDialog('刪除專案「'+cur.name+'」？無法復原（資料夾「備份」裡有舊資料）。', async()=>{ await run({op:'delete', id:cur.id},'已刪除'); }), 'danger')),
    h('div',{class:'tools'}, btn('匯出（可勾選頁面）', ()=>{ m.close(); exportDialog(); }), btn('匯入專案檔', ()=>{ m.close(); importProjectDialog(); }))]);
}
function checks(src){
  const items=[['plcs','PLC 連線設定（'+src.plcs.length+'）'], ...src.ioPages.map(g=>['io:'+g.id,'IO 頁：'+g.name]), ...src.manual.map(g=>['man:'+g.id,'手動頁：'+g.name]),
    ['alarms','異常清單（'+src.alarms.length+'）'], ['resets','復歸按鈕（'+src.resets.length+'）'], ['names','名稱清單（'+src.names.length+'）'], ['rec','異常記錄的擷取項目與採樣時間（'+src.rec.length+'）']];
  const boxes=items.map(([k,t])=>{ const c=h('input',{type:'checkbox', checked:true, 'data-k':k}); return {k,c,el:h('label',{style:'display:block;padding:6px 0'}, c, ' '+t)}; });
  const pick=()=>{ const on=new Set(boxes.filter(b=>b.c.checked).map(b=>b.k));
    const o={name:src.name, plcs:src.plcs, ioPages:src.ioPages.filter(g=>on.has('io:'+g.id)), manual:src.manual.filter(g=>on.has('man:'+g.id)),
      alarms:on.has('alarms')?src.alarms:[], resets:on.has('resets')?src.resets:[], names:on.has('names')?src.names:[], rec:on.has('rec')?src.rec:[], recCfg:src.recCfg};
    if(!on.has('plcs')){ const used=new Set([...o.ioPages.flatMap(g=>g.points), ...o.manual.flatMap(g=>g.rows), ...o.alarms, ...o.resets, ...o.rec].map(x=>x.plc)); o.plcs=src.plcs.filter(p=>used.has(p.id)); }
    return o; };
  return {el:boxes.map(b=>b.el), pick};
}
function exportDialog(){
  const c=checks(S.project);
  modal('匯出「'+S.project.name+'」', [h('p',{},'勾選要帶走的內容。被勾選頁面用到的 PLC 設定一定會一起匯出。'), c.el], async()=>{
    const data=Object.assign({app:'plcmonitor'}, c.pick());
    download(S.project.name+'.plcproj.json', new Blob([JSON.stringify(data,null,1)],{type:'application/json'}));
  }, '匯出');
}
function mergeProject(p, src){
  const map={};
  src.plcs.forEach(c=>{ let x=p.plcs.find(y=>y.name===c.name); if(!x){ x=Object.assign(clone(c),{id:uid()}); p.plcs.push(x); } map[c.id]=x.id; });
  const re=o=>Object.assign(clone(o), {id:uid(), plc:map[o.plc]});
  src.ioPages.forEach(g=>p.ioPages.push({id:uid(), name:g.name, points:g.points.map(re)}));
  src.manual.forEach(g=>p.manual.push({id:uid(), name:g.name, rows:g.rows.map(re)}));
  src.alarms.map(re).forEach(a=>{ if(!p.alarms.some(x=>x.plc===a.plc&&x.dev===a.dev)) p.alarms.push(a); });
  src.resets.map(re).forEach(a=>{ if(!p.resets.some(x=>x.plc===a.plc&&x.dev===a.dev)) p.resets.push(a); });
  src.rec.map(re).forEach(a=>{ if(!p.rec.some(x=>x.plc===a.plc&&x.dev===a.dev)) p.rec.push(a); });
  src.names.forEach(n=>{ if(!p.names.some(x=>x.plc===n.plc&&x.dev===n.dev&&x.plus===n.plus)) p.names.push(clone(n)); });
}
function importProjectDialog(){
  let c=null;
  const box=h('div',{});
  const file=h('input',{type:'file', accept:'.json', onchange:async()=>{ c=null; box.replaceChildren(); m.err.textContent='';
    try{ const d=JSON.parse(await file.files[0].text()); if(d.app!=='plcmonitor'||!Array.isArray(d.plcs)) throw 0;
      for(const k of ['ioPages','manual','alarms','resets','names','rec']) d[k]=d[k]||[]; c=checks(d); box.replaceChildren(...c.el); if(!name.value.trim()) name.value=d.name; }
    catch(e){ m.err.textContent='這不是本軟體匯出的專案檔'; } }});
  const mode=select([['new','匯入成新專案'],['merge','併入目前專案「'+S.project.name+'」']], 'new');
  const name=input('');
  const m=modal('匯入專案檔', [h('div',{class:'fields'}, field('檔案',file), field('方式',mode), field('新專案名稱',name)), box], async()=>{
    if(!c) throw new Error('請先選擇檔案');
    const data=c.pick();
    if(mode.value==='merge') await save(p=>mergeProject(p,data));
    else setState(await api('/api/projects',{op:'import', name:name.value, data}));
    toast('匯入完成');
  }, '匯入');
}
