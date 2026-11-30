// Both the live device page and the disconnected viewer read the same saved trace format.
function initHopComparison(panel, options) {
  const summary = panel.querySelector("[data-summary]");
  const matrix = panel.querySelector("[data-matrix]");
  const pager = panel.querySelector("[data-pager]");
  const plot = panel.querySelector("[data-plot]");
  const chartHost = plot.querySelector(".hop-chart");
  const fullTime = new Intl.DateTimeFormat("zh-CN", {
    year:"numeric", month:"2-digit", day:"2-digit", hour:"2-digit", minute:"2-digit", second:"2-digit", hour12:false
  });
  const stamp = ms => fullTime.format(ms);
  const formatMs = n => Number(n.toFixed(2)) + " ms";
  const filtered = Boolean(options.from || options.to);
  const pageSize = 10;
  let rounds = [], hops = [], page = 0, selectedHop = null, selectedIP = "";
  let chart, revision = 0, controller;
  const expanded = new Set();
  const responders = new Map();
  const observer = new ResizeObserver(() => chart?.resize());
  observer.observe(chartHost);

  function element(tag, text) {
    const el = document.createElement(tag);
    if (text !== undefined) el.textContent = text;
    return el;
  }
  function button(text, callback) {
    const el = element("button", text);
    el.type = "button";
    el.className = "button";
    el.onclick = callback;
    return el;
  }
  function stats() {
    return {sent:0, replies:0, sum:0, min:Infinity, max:0, timeouts:0, errors:0, unreachable:false};
  }
  function reply(s, ns) {
    // Go omits RTT when Windows reports a sub-millisecond reply as zero.
    const ms = (ns ?? 0) / 1e6;
    s.replies++;
    s.sum += ms;
    s.min = Math.min(s.min, ms);
    s.max = Math.max(s.max, ms);
  }
  function summarize(raw) {
    const round = {at:Date.parse(raw.started), end:Date.parse(raw.completed), address:raw.address,
      episode:raw.episode, interval:raw.interval_ns / 1e6 || options.interval,
      hops:new Map(), target:null, reached:raw.result?.Reached, failed:Boolean(raw.message)};
    for (const hop of raw.result?.Hops || []) {
      const all = stats(), target = stats(), ips = new Map();
      // Older records may have only the representative result of a hop.
      const legacy = !hop.Attempts?.length;
      all.legacy = target.legacy = legacy;
      const attempts = hop.Attempts?.length ? hop.Attempts : [{Address:hop.Address, Result:hop.Result,
        Sent:Boolean(hop.Result?.outcome && hop.Result.outcome !== "local_error")}];
      for (const attempt of attempts) {
        const outcome = attempt.Result?.outcome;
        if (attempt.Sent) all.sent++;
        if (outcome === "local_error") all.errors++;
        if (!attempt.Sent) continue;
        if (outcome === "timeout") all.timeouts++;
        if (outcome === "unreachable") all.unreachable = true;
        if (!attempt.Address || !["passed","hop_reply","unreachable"].includes(outcome)) continue;
        reply(all, attempt.Result.rtt_ns);
        if (!ips.has(attempt.Address)) ips.set(attempt.Address, stats());
        reply(ips.get(attempt.Address), attempt.Result.rtt_ns);
        if (outcome === "passed") reply(target, attempt.Result.rtt_ns);
      }
      target.sent = all.sent;
      target.timeouts = all.timeouts;
      target.errors = all.errors;
      if (target.replies) round.target = target;
      if (all.errors) round.failed = true;
      round.hops.set(hop.Number, {all, ips, addresses:[...ips.keys()].sort()});
    }
    return round;
  }
  function cellValue(round, number, ip) {
    if (number === null) {
      return round.target ? {s:round.target} : {label:round.reached ? "目标无延迟样本" : round.failed ? "探测异常" : "目标未到达"};
    }
    const hop = round.hops.get(number);
    if (!hop) return {label:"未探测"};
    const s = hop.all;
    if (ip && s.replies) {
      if (!hop.ips.has(ip)) return {label:"该 IP 未回应"};
      return {s:{...hop.ips.get(ip), sent:s.sent, legacy:s.legacy}};
    }
    if (s.replies) return {s};
    if (s.errors) return {label:"探测异常", s};
    if (s.timeouts && s.timeouts === s.sent) return {label:ip ? "整跳超时" : "超时", s};
    return {label:s.unreachable ? "不可达" : "未探测", s};
  }
  function describe(v) {
    const s = v.s;
    if (s?.legacy) return (s.replies ? "RTT "+formatMs(s.sum/s.replies) : v.label)+" · 采样数未记录";
    if (!s?.replies) return [v.label, s?.sent ? "回应 0/"+s.sent : ""].filter(Boolean).join(" · ");
    return "平均 "+formatMs(s.sum/s.replies)+" · 最小 "+formatMs(s.min)+" · 最大 "+formatMs(s.max)+
      " · 回应 "+s.replies+"/"+s.sent+(s.unreachable?" · 有不可达回应":"");
  }
  function indexHops() {
    const numbers = new Set(), previous = new Map();
    responders.clear();
    let lastTarget;
    for (const round of rounds) {
      if (round.address !== lastTarget) previous.clear();
      lastTarget = round.address;
      for (const [number, hop] of round.hops) {
        numbers.add(number);
        if (!hop.addresses.length) continue;
        if (!responders.has(number)) responders.set(number,new Set());
        for (const address of hop.addresses) responders.get(number).add(address);
        const prior = previous.get(number);
        if (prior && prior.join() !== hop.addresses.join()) hop.changedFrom = prior;
        previous.set(number, hop.addresses);
      }
    }
    hops = [...numbers].sort((a,b) => a-b);
    if (!numbers.has(selectedHop)) {
      selectedHop = hops[0] ?? null;
    }
    if (!responders.get(selectedHop)?.has(selectedIP)) selectedIP = "";
  }
  function select(number, ip) {
    selectedHop = number;
    selectedIP = ip;
    drawTable();
    drawChart();
    matrix.querySelector('button[aria-pressed="true"]')?.focus({preventScroll:true});
  }
  function addRow(body, visible, number, ip="", addresses=[]) {
    const target = number === null;
    const row = body.insertRow();
    const header = element("th");
    header.scope = "row";
    row.append(header);
    if (target) {
      row.className = "hop-target";
      header.textContent = "目标端";
    } else {
      const label = ip || "第 "+number+" 跳";
      const choose = button(label, () => select(number,ip));
      choose.className = "hop-choice";
      const selected = selectedHop === number && ip === selectedIP;
      choose.setAttribute("aria-pressed", String(selected));
      row.classList.toggle("hop-selected",selected);
      header.append(choose);
      if (!ip && addresses.length > 1) {
        const toggle = button(expanded.has(number)?"收起 IP":"展开 IP", () => {
          if (expanded.has(number)) {
            expanded.delete(number);
            if (selectedHop === number && selectedIP) { select(number,""); return; }
          } else expanded.add(number);
          drawTable();
        });
        toggle.className = "hop-expand";
        toggle.setAttribute("aria-expanded",String(expanded.has(number)));
        header.append(toggle);
      }
      row.onclick = e => { if (!e.target.closest("button")) select(number,ip); };
    }
    for (const round of visible) {
      const cell = row.insertCell(), v = cellValue(round,number,ip);
      const s = v.s, hop = round.hops.get(number);
      const count = s?.sent ? s.replies+"/"+s.sent : "";
      cell.append(element("span", v.label || formatMs(s.sum/s.replies)));
      if (s?.legacy) cell.append(element("small","采样数未记录"));
      else if (count) cell.append(element("small","回应 "+count));
      if (!ip) {
        const addresses = target ? [round.address] : hop?.addresses || [];
        if (addresses.length) cell.append(element("small",addresses.join(" / ")));
        if (hop?.changedFrom) {
          const change = element("strong","回应 IP 变化");
          change.title = hop.changedFrom.join(" / ")+" → "+addresses.join(" / ");
          cell.append(change);
        }
      }
      cell.title = stamp(round.at)+" · "+describe(v);
      if (v.label) cell.dataset.state = v.label;
    }
  }
  function drawTable() {
    matrix.replaceChildren();
    pager.replaceChildren();
    if (!rounds.length) return;
    // Page zero is the most recent ten rounds, displayed oldest first.
    const end = rounds.length-page*pageSize;
    const visible = rounds.slice(Math.max(0,end-pageSize),end);
    const table = element("table");
    const header = table.createTHead().insertRow();
    header.append(element("th","跳点 / 检测时间"));
    for (const r of visible) {
      const th = element("th", stamp(r.at));
      th.title = r.address;
      header.append(th);
    }
    const body = table.createTBody();
    for (const number of hops) {
      const addresses = [...(responders.get(number) || [])].sort();
      addRow(body,visible,number,"",addresses);
      if (expanded.has(number)) for (const ip of addresses) addRow(body,visible,number,ip);
    }
    addRow(body,visible,null);
    matrix.append(table);
    if (rounds.length>pageSize) {
      const older=button("较早 10 轮",()=>{page++;drawTable();});
      const newer=button("较近 10 轮",()=>{page--;drawTable();});
      older.disabled=end<=pageSize;
      newer.disabled=page===0;
      pager.append(older,element("span","第 "+(page+1)+" / "+Math.ceil(rounds.length/pageSize)+" 页"),newer);
    }
  }
  function drawChart() {
    plot.hidden = !rounds.length;
    if (plot.hidden) {chart?.clear();return;}
    const name=selectedHop===null?"":"第 "+selectedHop+" 跳"+(selectedIP?" · "+selectedIP:"");
    plot.querySelector("[data-title]").textContent=name ? name+" 与目标端延迟" : "目标端延迟";
    if (!window.echarts) return;
    chart ??= echarts.init(chartHost);
    const byTime=new Map(rounds.map(r=>[r.at,r]));
    function series(label,number,ip,color) {
      const data=[];
      let previous;
      for(const r of rounds) {
        // Legacy samples have no episode ID; a skipped interval leaves a break.
        if(previous && (r.address!==previous.address || r.episode!==previous.episode ||
            r.at-previous.end>r.interval*1.5 || r.hops.get(number)?.changedFrom)) {
          data.push([(previous.at+r.at)/2,null]);
        }
        const value=cellValue(r,number,ip);
        data.push([r.at,value.s?.replies ? value.s.sum/value.s.replies : null]);
        previous=r;
      }
      return {name:label,type:"line",data,connectNulls:false,showSymbol:true,symbolSize:6,
        itemStyle:{color},lineStyle:{color,width:2,type:number===null?"dashed":"solid"}};
    }
    const lines = name ? [series(name,selectedHop,selectedIP,"#28599a")] : [];
    lines.push(series("目标端",null,"","#a84a16"));
    const zoom = chart.getOption()?.dataZoom?.[0];
    chart.setOption({
      animation:false, legend:{data:lines.map(l=>l.name)},
      grid:{top:40,left:60,right:25,bottom:60},
      xAxis:{type:"time",min:options.from || undefined,max:options.to || undefined},
      yAxis:{type:"value",name:"RTT (ms)",min:0},
      dataZoom:[{type:"slider",bottom:4,height:20,filterMode:"none",start:zoom?.start ?? 0,end:zoom?.end ?? 100}],
      tooltip:{trigger:"axis",renderMode:"richText",formatter:items=>{
        const round=items.map(item=>byTime.get(item.value[0])).find(Boolean);
        if(!round)return "";
        return [stamp(round.at),...(name?[name+"  "+describe(cellValue(round,selectedHop,selectedIP))]:[]),
          "目标端  "+describe(cellValue(round,null,""))].join("\n");
      }},
      series:lines
    },{notMerge:true});
    chart.resize();
  }
  async function refresh() {
    controller?.abort();
    controller=new AbortController();
    const generation=++revision, signal=controller.signal;
    const end=options.to || options.now(), start=options.from || 0;
    const limit=filtered ? 64 : pageSize;
    let before="9223372036854775807";
    const next=[];
    try {
      if(!rounds.length)summary.textContent="正在读取逐跳样本…";
      while(start<end) {
        const batch=await options.read(start,end,before,limit,signal);
        if(generation!==revision)return;
        for(const row of batch)next.push(summarize(typeof row.sample==="string"?JSON.parse(row.sample):row.sample));
        if(!filtered || batch.length<limit)break;
        before=batch[batch.length-1].cursor;
        await new Promise(resolve=>setTimeout(resolve,0));
        if(generation!==revision)return;
      }
      rounds=next.reverse();
      page=Math.min(page,Math.max(0,Math.ceil(rounds.length/pageSize)-1));
      indexHops();
      const windowLabel=filtered?(start?stamp(start):"最早记录")+" 至 "+stamp(end):"最近 10 轮";
      summary.textContent=windowLabel+" · "+(rounds.length?rounds.length+" 轮检测，单元格为平均往返延迟":"暂无路径检测样本");
      drawTable();drawChart();
    }catch(error) {if(generation===revision)summary.textContent="逐跳样本读取失败 · "+error.message;}
  }
  return {refresh,dispose(){revision++;controller?.abort();observer.disconnect();chart?.dispose();}};
}

(() => {
  const host=document.getElementById("device-hop-panel");
  if(!host)return;
  const started=performance.now(), server=Number(host.dataset.now);
  const comparison=initHopComparison(host.querySelector(".hop-comparison"),{
    from:Number(host.dataset.from),to:Number(host.dataset.to),interval:Number(host.dataset.interval),
    now:()=>Math.floor(server+performance.now()-started+1),
    async read(from,to,before,limit,signal) {
      const res=await fetch(host.dataset.url+"?"+new URLSearchParams({from,to,before,limit}),{signal});
      if(!res.ok)throw Error("HTTP "+res.status);
      return res.json();
    }
  });
  let latest=document.getElementById("trace-history").dataset.latest;
  document.addEventListener("htmx:afterSwap",()=>{
    const marker=document.getElementById("trace-history")?.dataset.latest;
    if(marker!==latest){latest=marker;comparison.refresh();}
  });
  comparison.refresh();
})();
