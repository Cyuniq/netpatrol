// Shared by the live service and the disconnected SQLite viewer.
function initPatrol(snapshotTime, read, openDevice) {
  const el = id => document.getElementById(id);
  const range = el("patrol-range"), area = el("patrol-area");
  const labels = {healthy:"正常", partial:"部分异常", down:"不可达", unknown:"无数据"};
  const colors = {healthy:"#208169", partial:"#ce8a19", down:"#c94646", unknown:"#d9dfe4"};
  const pages = new Map();
  let rows = [], from, to, request = 0;
  const elapsedClock = performance.now();
  const serverClock = Number(el("patrol").dataset.now);
  const now = () => snapshotTime || serverClock + performance.now() - elapsedClock;
  const stamp = ms => new Date(ms).toLocaleString("zh-CN", {hour12:false});
  function fieldTime(ms) {
    const date = new Date(ms);
    return new Date(ms-date.getTimezoneOffset()*60000).toISOString().slice(0,19);
  }
  function period(kind) {
    const end = new Date(now());
    if (kind==="yesterday") end.setHours(0,0,0,0);
    const start = new Date(end);
    if (kind==="yesterday") start.setDate(start.getDate()-1);
    else start.setTime(end.getTime()-(kind==="week"?7:1)*86400000);
    setRange(start.getTime(),end.getTime());
  }
  function setRange(a,b) {
    range.elements.from.value=fieldTime(a);
    range.elements.to.value=fieldTime(b);
  }
  function duration(ms) {
    const sec=Math.round(ms/1000), hours=Math.floor(sec/3600), minutes=Math.floor(sec/60)%60;
    return (hours?hours+" 小时 ":"")+(minutes?minutes+" 分 ":"")+(sec%60 || (!hours&&!minutes)?sec%60+" 秒":"");
  }
  function action(text, handler) {
    const button=document.createElement("button");
    button.className="button"; button.type="button"; button.textContent=text;
    button.onclick=handler;
    return button;
  }
  function device(row) {
    const name=row.name+" · "+row.code;
    const start=from===to ? row.start : from, end=from===to ? row.finish : to;
    if(openDevice) return action(name,()=>openDevice(row.device,end>start?start:0,end>start?end:0));
    const link=document.createElement("a");
    link.href="/devices/"+row.device+(end>start?"?"+new URLSearchParams({from:start,to:end})+"#device-traces":"");
    link.textContent=name;
    return link;
  }
  function renderPoint(){
    const devices=new Map();
    for(const row of rows){
      if(row.state || !devices.has(row.device))devices.set(row.device,row);
    }
    const counts={healthy:0,partial:0,down:0,unknown:0};
    const all=[...devices.values()];
    for(const row of all)counts[row.state || "unknown"]++;
    el("patrol-status").textContent=stamp(from)+" · 共 "+all.length+" 台 · 离线 "+counts.down+
      " 台 · 部分异常 "+counts.partial+" 台 · 正常 "+counts.healthy+" 台 · 无数据 "+counts.unknown+" 台";
    const selected=el("point-state").value;
    table("point-devices",["设备","当时状态","该状态首次观测"],all.filter(row=>!selected || (row.state || "unknown")===selected),
      row=>[device(row),labels[row.state || "unknown"],row.state?stamp(row.start):"—"]);
    el("patrol-point").hidden=false;
  }
  function showArea(row) {
    return action("同期区域",()=>{
      area.value=String(row.area);
      if(area.selectedIndex<0) area.value="0";
      const a = Math.max(from,row.start-60000), b = Math.min(to,row.finish+60000);
      if(b-a>=1000) setRange(a,b);
      el("affected-only").checked=false;
      refresh().then(()=>el("timeline").scrollIntoView());
    });
  }
  function table(id,columns,data,cells,size=50) {
    const root=el(id);
    root.replaceChildren();
    if(!data.length){root.textContent="没有匹配记录";return;}
    const page=Math.min(pages.get(id)||0,Math.ceil(data.length/size)-1);
    const t=document.createElement("table"),wrap=document.createElement("div");
    wrap.className="table-wrap";
    const header=t.createTHead().insertRow();
    for(const label of columns){const th=document.createElement("th"); th.textContent=label;header.append(th);}
    const body=t.createTBody();
    for(const item of data.slice(page*size,(page+1)*size)){
      const tr=body.insertRow();
      for(const value of cells(item)){
        const td=tr.insertCell();
        if(value instanceof Node)td.append(value); else td.textContent=value;
      }
    }
    wrap.append(t);root.append(wrap);
    if(data.length>size) {
      const nav=document.createElement("nav");nav.className="pagination";
      const turn=step=>{pages.set(id,page+step);table(id,columns,data,cells,size);};
      const prev=action("上一页",()=>turn(-1)), next=action("下一页",()=>turn(1));
      prev.disabled=page===0;next.disabled=(page+1)*size>=data.length;
      nav.append(prev," "+(page+1)+" / "+Math.ceil(data.length/size)+" 页 ",next);root.append(nav);
    }
  }
  function timeline(item) {
    const canvas=document.createElement("canvas");
    canvas.className="patrol-strip";canvas.width=1200;canvas.height=24;
    canvas.setAttribute("aria-label",item.meta.name+" 状态时间线");
    const ctx=canvas.getContext("2d");
    function draw(){
      ctx.fillStyle=colors.unknown;ctx.fillRect(0,0,canvas.width,canvas.height);
      for(const span of item.spans){
        const x=(Math.max(from,span.start)-from)/(to-from)*canvas.width;
        const end=(Math.min(to,span.finish)-from)/(to-from)*canvas.width;
        ctx.fillStyle=colors[span.state] || colors.unknown;
        ctx.fillRect(x,0,Math.max(1,end-x),canvas.height);
      }
    }
    draw();
    const position=e=>Math.min(1,Math.max(0,(e.clientX-canvas.getBoundingClientRect().left)/canvas.getBoundingClientRect().width));
    let anchor=null;
    canvas.onpointerdown=e=>{anchor=position(e);canvas.setPointerCapture(e.pointerId);};
    canvas.onpointermove=e=>{
      const pos=position(e), at=from+(to-from)*pos;
      if(anchor!==null){
        draw();ctx.fillStyle="rgba(0,0,0,.32)";
        ctx.fillRect(Math.min(anchor,pos)*canvas.width,0,Math.abs(anchor-pos)*canvas.width,canvas.height);
      } else {
        const span=item.spans.find(s=>s.start<=at && s.finish>at);
        canvas.title=stamp(at)+" · "+(labels[span?.state]||"无数据");
      }
    };
    canvas.onpointercancel=()=>{anchor=null;draw();};
    canvas.onpointerup=e=>{
      if(anchor===null)return;
      const pos=position(e), a=from+(to-from)*Math.min(anchor,pos), b=from+(to-from)*Math.max(anchor,pos);
      anchor=null;draw();
      if(b-a<1000 || (b-a)/(to-from)<0.003)return;
      setRange(a,b);el("affected-only").checked=true;refresh();
    };
    return canvas;
  }
  function render(){
    const devices=new Map(),incidents=[];
    for(const row of rows){
      if(!devices.has(row.device))devices.set(row.device,{meta:row,spans:[],count:0,ms:0,affected:false});
      const d=devices.get(row.device);
      if(!row.state)continue;
      d.spans.push(row);
      if(row.state!=="down" && row.state!=="partial")continue;
      d.affected=true;
      const elapsed=Math.max(0,Math.min(to,row.finish)-Math.max(from,row.start));
      if(row.state==="down"){
        if(row.start>=from)d.count++;
        d.ms+=elapsed;
      }
      incidents.push({row,elapsed});
    }
    const all=[...devices.values()];
    const byMetric=(key,id,title)=>table(id,["设备",title],all.filter(d=>d[key]>0)
      .sort((a,b)=>b[key]-a[key] || a.meta.device-b.meta.device),
      d=>[device(d.meta),key==="count"?d.count:duration(d.ms)],10);
    byMetric("count","rank-count","新发生次数");byMetric("ms","rank-time","累计时长");
    table("patrol-timeline",["设备",stamp(from)+" — "+stamp(to)],all.filter(d=>!el("affected-only").checked || d.affected),
      d=>[device(d.meta),timeline(d)]);
    incidents.sort((a,b)=>b.row.start-a.row.start || a.row.device-b.row.device);
    table("patrol-incidents",["设备","状态","首次观测","结束时间 / 结果","时段内时长","区域"],incidents,({row,elapsed})=>{
      let end;
      if(row.ending==="open")end="仍在持续";
      else if(row.ending==="gap")end=stamp(row.finish)+" · 后续缺样";
      else end=stamp(row.finish)+" · 转为"+(labels[row.ending]||"无数据");
      return [device(row),labels[row.state],stamp(row.start),end,duration(elapsed),showArea(row)];
    });
    let union=0, unionEnd=from, deviceTime=0;
    for(const {row,elapsed} of incidents.slice().reverse()){
      if(row.state!=="down")continue;
      const a=Math.max(from,row.start), b=Math.min(to,row.finish);
      union+=Math.max(0,b-Math.max(unionEnd,a));unionEnd=Math.max(unionEnd,b);
      deviceTime+=elapsed;
    }
    const offline=all.filter(d=>d.spans.some(s=>s.state==="down")).length;
    el("patrol-status").textContent=all.length+" 台设备 · "+offline+" 台曾离线 · "+all.filter(d=>d.affected).length+" 台出现异常 · "+
      incidents.length+" 个异常时段 · 有设备不可达 "+duration(union)+" · 各设备不可达时长合计 "+duration(deviceTime);
    el("patrol-content").hidden=false;
  }
  async function refresh(){
    const generation=++request;
    el("patrol-content").hidden=el("patrol-point").hidden=true;
    const point=range.elements.mode.value==="point";
    const a=Date.parse((point?range.elements.at:range.elements.from).value);
    const b=point?a:Date.parse(range.elements.to.value);
    if(point && (!Number.isFinite(a) || a<=0 || a>now())){
      el("patrol-status").textContent="请选择不晚于当前数据时间的有效时间点。";return;
    }
    if(!point && (!Number.isFinite(a)||!Number.isFinite(b)||b<=a || b>now()+1000 || b-a>180*86400000)){
      el("patrol-status").textContent="请选择 180 天以内且不晚于当前数据时间的有效时段。";return;
    }
    el("patrol-status").textContent="正在查询…";
    try {
      const result=await read(a,b,Number(area.value));
      if(generation!==request)return;
      rows=result;from=a;to=b;pages.clear();
      if(point)renderPoint();else render();
    }catch(ex){if(generation===request)el("patrol-status").textContent="查询失败 · "+ex.message;}
  }
  range.onsubmit=e=>{e.preventDefault();refresh();};
  area.onchange=refresh;
  function showMode(){
    const point=range.elements.mode.value==="point";
    for(const input of [range.elements.at,range.elements.from,range.elements.to]){
      input.disabled=input.parentElement.hidden=point!==(input===range.elements.at);
    }
    for(const button of range.querySelectorAll("[data-period]"))button.hidden=point;
  }
  range.elements.mode.onchange=()=>{showMode();refresh();};
  el("point-state").onchange=()=>{pages.delete("point-devices");renderPoint();};
  for(const button of range.querySelectorAll("[data-period]"))button.onclick=()=>{period(button.dataset.period);refresh();};
  el("affected-only").onchange=()=>{pages.delete("patrol-timeline");render();};
  period("day");
  if (!snapshotTime) {
    const params=new URLSearchParams(location.search);
    const a=Number(params.get("from")), b=Number(params.get("to"));
    if (a>0 && b>a && b<=now() && b-a<=180*86400000) setRange(a,b);
  }
  range.elements.mode.value="range";
  range.elements.at.value=range.elements.to.value;
  el("point-state").value="down";
  showMode();
  return {refresh};
}
if(document.getElementById("patrol")?.dataset.now){
  const patrol=initPatrol(0,async(from,to,area)=>{
    const res=await fetch("/patrol/data?"+new URLSearchParams(from===to?{at:from,area}:{from,to,area}));
    if(!res.ok)throw Error(await res.text());
    return res.json();
  });
  patrol.refresh();
}
