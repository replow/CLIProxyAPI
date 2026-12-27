function installModelBoard(getData, getKeys) {
  "use strict";
  const css=__BOARD_STYLE__;
  const colors=['#1765ff','#15c5f1','#ff9000','#35c987','#9666ff','#f2648d','#3b9fe6','#edbe35','#13b6aa','#c277df','#ff7059','#91bc4c'];
  const ink=(i)=>colors[i]||`hsl(${(i*137.508)%360} 72% 57%)`;
  const icons={
    wallet:'M4 7h15a2 2 0 0 1 2 2v10H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h14v3M3 11h5l2 2h4l2-2h5',
    pie:'M10 3.2A9 9 0 1 0 20.8 14H10ZM14 2.3V10h7.7A9 9 0 0 0 14 2.3Z',
    bars:'M3 3v17a1 1 0 0 0 1 1h17M8 16V9m5 7V4m5 12v-5',
    area:'M3 3v17a1 1 0 0 0 1 1h17M7 16v-4l4-4 4 3 5-6v11Z',
    refresh:'M20 10a8.3 8.3 0 0 0-14-4L3 9m0 0h6M3 9V3m1 11a8.3 8.3 0 0 0 14 4l3-3m0 0h-6m6 0v6',
    down:'m6 9 6 6 6-6',up:'m6 15 6-6 6 6',clock:'M12 7v5l3 2M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z',
    table:'M3 5h18v14H3zM3 10h18M3 14.5h18M10 10v9',info:'M12 11v5m0-9v.5M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z'
  };
  const icon=(name,size=17)=>`<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${icons[name]}"/></svg>`;
  const esc=x=>String(x).replace(/[&<>"']/g,k=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[k]));
  const num=n=>Number(n).toLocaleString('en-US');
  const trim=(n,dec)=>String(+n.toFixed(dec));
  const compact=n=>n>=1e9?trim(n/1e9,2)+'B':n>=1e6?trim(n/1e6,2)+'M':n>=1e4?trim(n/1e3,1)+'K':num(n);
  const usd=x=>'$'+x.toLocaleString('en-US',{minimumFractionDigits:2,maximumFractionDigits:10});
  const moneyTick=x=>x&&x<1e-4?x.toExponential(1):trim(x,Math.min(10,Math.max(2,2-Math.floor(Math.log10(x||1)))));
  const pct=n=>n>0&&n<.001?'<0.1%':trim(n*100,1)+'%';
  const dot=c=>`<span class="dot" style="--dot:${c}"></span>`;
  const pad=n=>String(n).padStart(2,'0');
  const time=(t,part='both')=>{
    const d=new Date((t+28800)*1000);
    const day=pad(d.getUTCMonth()+1)+'-'+pad(d.getUTCDate()), hm=pad(d.getUTCHours())+':'+pad(d.getUTCMinutes());
    return part==='day'?day:part==='hm'?hm:day+' '+hm;
  };
  const day=t=>Math.floor((t+28800)/86400)*86400-28800;
  const dates=(from,to,step)=>Array.from({length:Math.floor((to-from)/step)+1},(_,i)=>from+i*step);
  const sum=(a,key)=>a.reduce((s,m)=>s+m[key],0);
  const opts=['近 24 小时','近 7 天','近 30 天'];
  const totals=['calls','errors','live','known','tokens','input','output','cached','usd','priced'];
  function aggregate(data,period,unit) {
    const end=data.updated, days=[1,7,30][period];
    const start=period?day(end)-(days-1)*86400:Math.floor(end/3600)*3600-23*3600;
    const step=period?86400:3600, x=dates(start,end,step);
    const metric=unit==='usd'?'usd':'tokens';
    const first=Math.max(data.since,start);
    const recent=end-first<6900&&data.since>=start;
    const uStep=recent?(end-first<2100?60:300):step;
    const uStart=recent?Math.floor(first/uStep)*uStep:step===86400?day(first):Math.floor(first/step)*step;
    const u=dates(uStart,end,uStep), lookup=new Map();
    const estimates=new Map((data.estimates||[]).map(e=>[e[0]+'|'+e[1],e]));
    for (const row of data.rows) {
      const [at,name]=row;
      if(at<start||at>end||row[2]<1)continue;
      let m=lookup.get(name);
      if(!m){
        m={name,estimated:0,estimatedUSD:0,reportedUSD:0,trend:x.map(()=>0),spend:u.map(()=>0)};
        for(const k of totals)m[k]=0;
        lookup.set(name,m);
      }
      totals.forEach((k,i)=>{m[k]+=row[i+2]});
      const [, ,count,amount]=estimates.get(at+'|'+name)||[0,'',0,0];
      m.estimated+=count;
      m.estimatedUSD+=amount;
      m.reportedUSD+=row[10];
      m.priced+=count;
      m.usd+=amount;
      m.trend[Math.floor((at-start)/step)]+=row[2];
      if(row[4]>0)m.spend[Math.max(0,Math.floor((at-uStart)/uStep))]+=(metric==='usd'?row[10]+amount:row[6]);
    }
    const models=[...lookup.values()].sort((a,b)=>b.calls-a.calls||a.name.localeCompare(b.name));
    models.forEach((m,i)=>{m.color=ink(i);m.index=i});
    const spend=models.filter(m=>m[metric==='usd'?'priced':'known']>0).sort((a,b)=>b[metric]-a[metric]);
    return {models,spend,metric,u,x,uStep,step,start,end};
  }
  // Monotone cubic splines keep each segment within its two observed endpoints.
  function curve(points) {
    if(!points.length)return '';
    let d=`M${points[0][0]},${points[0][1]}`;
    const dy=points.slice(1).map((p,i)=>p[1]-points[i][1]);
    const slope=i=>i===0?dy[0]:i===dy.length?dy[i-1]:
      dy[i-1]*dy[i]<=0?0:2*dy[i-1]*dy[i]/(dy[i-1]+dy[i]);
    for(let i=1;i<points.length;i++){
      const [x,y]=points[i-1], [x2,y2]=points[i], b=(x2-x)/3;
      d+=` C${x+b},${y+slope(i-1)/3} ${x2-b},${y2-slope(i)/3} ${x2},${y2}`;
    }
    return d;
  }
  function scale(max,integer) {
    if(max<=0)return [1,4];
    const pow=10**Math.floor(Math.log10(max/5));
    const tick=[1,1.5,2,2.5,3,4,5,6,8,10].map(n=>n*pow).find(n=>n>=max/5)||pow*10;
    const step=integer?Math.max(1,Math.ceil(tick)):tick;
    return [step,Math.max(3,Math.ceil(max/step-1e-9))];
  }
  const tabs=(group,names,n)=>`<div class="tabs ${group}" role="group" aria-label="${group==='period'?'时间范围':group==='spend'?'消耗图表':'调用图表'}">${names.map((t,i)=>`<button data-action="${group}" data-i="${i}" aria-pressed="${n===i}">${group==='spend'?icon(['bars','area','pie'][i],16):''}${t}</button>`).join('')}</div>`;
  class Board extends HTMLElement {
    constructor(){
      super();this.attachShadow({mode:"open"});
      this.period=0;this.unit='';this.spend=0;this.trend=0;this.pieMode=0;
      this.pages=[0,0];this.hiddenSets=[new Set(),new Set()];this.expanded=new Set();
      this.root=this.shadowRoot;
      this.root.innerHTML=`<style>${css}</style><div id="shell"><section id="main" aria-label="模型调用分析"></section></div>`;
      this.el=this.root.querySelector('#main');
      this.el.addEventListener("click",e=>this.click(e));
      this.el.addEventListener('pointerdown',e=>{
        if(!e.target.closest('.plot,.ring'))this.clearTips();
      });
      this.el.addEventListener("change",e=>{
        if(e.target.id==='key-filter'){
          this.keyID=e.target.value;
          this.pages=[0,0];this.hiddenSets.forEach(s=>s.clear());this.expanded.clear();
          this.render();this.root.getElementById('key-filter')?.focus({preventScroll:true});
        }
        if(e.target.id==='metric'){this.unit=e.target.value;this.pages[0]=0;this.hiddenSets[0].clear();this.render();this.root.getElementById('metric')?.focus({preventScroll:true})}
      });
      this.handleVis=()=>{if(!document.hidden&&Date.now()-(this.last||0)>15000)this.refresh()};
    }
    connectedCallback(){
      this.syncTheme=()=>{this.toggleAttribute('dark',document.documentElement.getAttribute('data-theme')==='dark')};
      this.syncTheme();
      this.mutation=new MutationObserver(this.syncTheme);
      this.mutation.observe(document.documentElement,{attributes:true,attributeFilter:['data-theme']});
      this.observer=new ResizeObserver(([entry])=>{
        const width=Math.round(entry.contentRect.width);
        if(width>0&&width!==this.width){this.width=width;if(this.data)this.draw()}
      });
      this.observer.observe(this);
      document.addEventListener('visibilitychange',this.handleVis);
      this.timer=setInterval(()=>{if(!document.hidden&&this.isConnected&&!this.root.activeElement?.matches('select')&&!this.el.querySelector('.tip.show'))this.refresh()},30000);
      this.refresh();
    }
    disconnectedCallback(){
      this.abort?.abort();this.abort=null;clearInterval(this.timer);clearTimeout(this.tipTimer);
      this.observer?.disconnect();this.mutation?.disconnect();
      document.removeEventListener('visibilitychange',this.handleVis);
    }
    clearTips(){
      this.el.querySelectorAll('.tip.show').forEach(e=>e.classList.remove('show'));
      this.el.querySelectorAll('.crosshair').forEach(e=>e.replaceChildren());
    }
    async refresh(){
      if(this.abort)return;
      const control=this.abort=new AbortController();
      if(!this.data)this.el.innerHTML=`<h1>模型调用分析</h1><div class="loading" role="status">正在读取调用统计…</div>`;
      this.el.querySelector('.refresh')?.classList.add('loadingIcon');
      try{
        const [data,keys]=await Promise.all([getData(control.signal),getKeys(control.signal).catch(()=>null)]);
        if(!this.isConnected||control.signal.aborted)return;
        if(data?.version!==1||!Array.isArray(data.rows)||!data.updated||!data.fields||data.fields.join()!==['at','model',...totals].join())throw Error("format");
        this.keys=keys;
        this.data=data;this.last=Date.now();this.failed=false;
      }catch(e){
        if(control.signal.aborted)return;
        this.failed=true;
        if(e?.status===401||e?.status===403)this.data=null;
      }finally{
        if(this.abort===control){this.abort=null;if(this.isConnected)this.render()}
      }
    }
    click(e){
      const b=e.target.closest('[data-action]');
      if(!b||b.disabled)return;
      const a=b.dataset.action, i=Number(b.dataset.i),k=Number(b.dataset.k);
      if(a==='reset'){this.hiddenSets[k].clear();this.draw();return}
      if(a==='pieMode'){this.pieMode=i;this.render();return}
      if(a==='refresh'){this.refresh();return}
      if(a==='showTokens'){this.unit='tokens';this.pages[0]=0;this.hiddenSets[0].clear();this.render();return}
      if(a==='period'||a==='spend'||a==='trend'){
        this[a]=i;
        if(a==='period'){this.pages=[0,0];this.hiddenSets.forEach(s=>s.clear());this.expanded.clear()}
      }
      if(a==='page'){this.pages[k]+=i;this.draw();return}
      if(a==='series'||a==='row'){
        const name=this.a.models[i]?.name;
        if(!name)return;
        const s=a==='series'?this.hiddenSets[k]:this.expanded;
        if(s.has(name))s.delete(name);else s.add(name);
        if(a==='series'){this.draw();return}
      }
      this.render();
    }
    render(){
      const active=this.root.activeElement, scroll=this.el.querySelector('.model-scroll')?.scrollLeft;
      const focus=active?.dataset.action?`[data-action="${active.dataset.action}"]${active.dataset.i?'[data-i="'+active.dataset.i+'"]':''}`:'';
      if(!this.data){
        this.el.innerHTML=`<h1>模型调用分析</h1><div class="loading" role="alert">暂时无法读取统计数据 <button class="btn" data-action="refresh">重新加载</button></div>`;return
      }
      const id=this.keyID||'', byKey=this.data.byKey||{};
      const labels=new Map(this.keys||[]);
      for(const k of Object.keys(byKey))if(!labels.has(k))labels.set(k,(this.keys?'已移除或未关联':'密钥')+' · '+k.slice(-6));
      if(id&&!labels.has(id))labels.set(id,'无可用记录 · '+id.slice(-6));
      const options=[...labels].sort((a,b)=>a[1].localeCompare(b[1],'zh-CN')).map(([k,label])=>`<option value="${esc(k)}" ${id===k?'selected':''}>${esc(label)}</option>`).join('');
      const d=id?{...this.data,rows:byKey[id]?.rows||[],estimates:byKey[id]?.estimates||[],since:this.data.keySince||this.data.since}:this.data;
      let a=aggregate(d,this.period,this.unit||'usd');
      if(!this.unit&&!a.spend.length)a=aggregate(d,this.period,'tokens');
      this.a=a;
      const isUSD=a.metric==='usd', total=sum(a.models,'calls'), covered=sum(a.models,isUSD?'priced':'known'),used=sum(a.models,a.metric);
      const stale=this.failed||!d.connected||Date.now()/1000-d.updated>100;
      const estimated=sum(a.models,'estimated'), reported=sum(a.models,'priced')-estimated;
      const cost=covered?(isUSD?(estimated?'≈ ':'')+usd(used):num(used)):'暂无数据';
      const feeds=Object.entries(d.pricing?.sources||{}).map(([name,at])=>esc(name)+' '+time(at)+(d.updated-at>86400?'（缓存超过 24 小时）':''));
      const note=isUSD?
        `上游实报 ${usd(sum(a.models,'reportedUSD'))}（${num(reported)} 次） · 估算 ${usd(sum(a.models,'estimatedUSD'))}（${num(estimated)} 次）${total>covered?' · '+num(total-covered)+' 次未计费或缺少数据':''}。估算按公开 Token 单价计算，可能与实际账单不同。`:
        `Token 自 ${time(d.since)} 起记录，费用以 USD 显示。`;

      const head=(id,title,total,type,names,t)=>`<header><div class="headrow"><span class="badge ${id}">${icon(type,19)}</span><h2>${title}</h2><span class="sum" title="${total}">${total==='暂无数据'?'':'总计'} ${total}</span>${id==='spend'?`<label class="select"><select id="metric" aria-label="消耗单位"><option value="usd" ${isUSD?'selected':''}>USD</option><option value="tokens" ${isUSD?'':'selected'}>Token</option></select>${icon('down',14)}</label>`:''}</div>${tabs(id,names,t)}</header>`;
      this.el.innerHTML=`<div class="toolbar"><div class="heading"><h1>模型调用分析</h1><span role="status" class="status ${stale?'offline':''}"><i></i>${stale?(this.failed?'更新失败':'等待同步'):time(d.updated,'hm')+' 更新'}</span></div><div class="tools">${tabs('period',opts,this.period)}<button class="btn refresh" title="刷新统计" aria-label="刷新统计" data-action="refresh">${icon('refresh',18)}</button></div></div>
      <div class="keybar"><label class="select">API Key<select id="key-filter" aria-label="按 API Key 筛选"><option value="">全部密钥</option>${options}</select>${icon('down',14)}</label>
      <span>${id&&!d.rows.length?'这把密钥暂无调用记录 · ':''}${d.keySince?'分密钥统计自 '+time(d.keySince)+' 开始，之前的记录仅计入全部密钥。':'正在等待分密钥数据。'}</span></div>
      <div class="charts">
      <section class="card">${head('spend','消耗分布',cost,'wallet',['柱状图','面积图','扇形图'],this.spend)}
        <div class="body" id="spendChart"></div>
      </section>
      <section class="card">${head('trend','模型调用分析',num(total),'pie',['调用趋势','调用次数分布','调用次数排行'],this.trend)}
        <div class="body" id="callChart"></div>
      </section></div>
      <div class="note">${icon('info',15)}<span>${note}<br>价表每 6 小时同步 · ${feeds.join(' · ')||'暂无可用价表'}。展开模型可查看单价。</span></div>
      ${this.table()}
      <footer>${icon('clock',14)}北京时间 · ${time(a.start)} 至 ${time(d.updated)}<span>每 30 秒刷新</span></footer>`;
      this.draw();
      if(scroll)this.el.querySelector('.model-scroll').scrollLeft=scroll;
      if(focus)this.el.querySelector(focus)?.focus({preventScroll:true});
    }
    priceDetails(m){
      const r=this.data.pricing?.rates?.[m.name];
      if(!r||!r.source)return '<div>暂无匹配的公开单价</div>';
      const prices=t=>[['输入',t.input],['缓存读取',t.cache],['缓存写入',t.write],['图片输入',t.image_input],['图片缓存',t.image_cache],['输出',t.output]]
        .filter(([,v])=>v!=null).map(([k,v])=>k+' '+usd(v)).join(' · ');
      const tiers=(r.tiers||[]).map(t=>`<div>输入超过 ${num(t.above)} Token · ${prices({...r,...t})}</div>`).join('');
      return `<div>当前参考价 · ${esc(r.source)} · ${time(r.updated)} · USD / 百万 Token</div><div>${prices(r)}</div>${tiers}`;
    }
    table(){
      const ms=this.a.models;
      const val=(m,k)=>m.known?num(m[k]):'—';
      return `<section class="card detail"><div class="tableTitle">${icon('table',18)}<h2>模型明细</h2><span>${ms.length} 个模型</span></div>
      <div class="model-scroll"><table><thead><tr><th>模型</th><th>调用次数</th><th class="wide">成功率</th><th class="wide">输入</th><th class="wide">缓存命中</th><th class="wide">输出</th><th class="wide">总 Token</th><th>费用 (USD)</th></tr></thead>
      <tbody>${ms.map(m=>{
        const open=this.expanded.has(m.name),rate=pct(1-m.errors/m.calls);
        return `<tr><td><button class="model" data-action="row" data-i="${m.index}" aria-expanded="${open}" title="${esc(m.name)}">${dot(m.color)}<span>${esc(m.name)}</span>${icon(open?'up':'down',14)}</button></td><td>${num(m.calls)}</td><td class="wide">${rate}</td><td class="wide">${val(m,'input')}</td><td class="wide">${val(m,'cached')}</td><td class="wide">${val(m,'output')}</td><td class="wide">${val(m,'tokens')}</td><td class="${m.priced?'':'muted'}">${m.priced?(m.estimated?'≈ ':'')+usd(m.usd):'—'}</td></tr>
        ${open?`<tr class="details"><td colspan="8"><b>${esc(m.name)}</b><div class="facts">${[['成功率',rate],['失败次数',num(m.errors)],['输入 Token',val(m,'input')],['缓存命中',val(m,'cached')],['输出 Token',val(m,'output')],['总 Token',val(m,'tokens')],['上报用量',num(m.known)+' 次'],['上游实报 · '+num(m.priced-m.estimated)+' 次',m.priced>m.estimated?usd(m.reportedUSD):'—'],['估算 · '+num(m.estimated)+' 次',m.estimated?usd(m.estimatedUSD):'—']].map(v=>`<div>${v[0]}<strong>${v[1]}</strong></div>`).join('')}</div><div style="margin-top:14px;line-height:1.8">${this.priceDetails(m)}</div></td></tr>`:''}`
      }).join('')}</tbody></table></div>${ms.length?'':'<div class="loading">所选时段暂无调用</div>'}</section>`;
    }
    draw(){
      if(!this.a||!this.el.querySelector('#callChart'))return;
      const {models,spend}=this.a;
      this.paint(this.el.querySelector('#spendChart'),spend,0);
      this.paint(this.el.querySelector('#callChart'),models,1);
    }
    paint(el,all,k){
      const w=el.clientWidth;
      if(!w)return;
      const kind=k?['line','pie','rank'][this.trend]:['bar','area','pie'][this.spend];
      const title=k?['调用趋势','调用次数分布','调用次数排行'][this.trend]:'';
      const isMoney=!k&&this.a.metric==='usd';
      const series=all.filter(m=>!this.hiddenSets[k].has(m.name));
      const pageSize=w>=540?6:w>=425?4:2;
      const pages=Math.ceil(all.length/pageSize);
      const page=this.pages[k]=Math.min(Math.max(0,this.pages[k]),Math.max(0,pages-1));
      const pageSeries=all.slice(page*pageSize,page*pageSize+pageSize);
      const height=w>=500?268:w<335?196:222;
      const h=height+(k?0:32);
      const chartW=Math.max(160,w-2*(w<440?14:22));
      const fmt=n=>isMoney?usd(n):num(n);
      const field=k?'calls':this.a.metric, total=sum(series,field);
      const sliceType=k&&this.pieMode?'donut':'solid';
      const buttons=k&&kind==='pie'?`<div class="switch" role="group" aria-label="占比图形">${['扇形图','环形图'].map((label,i)=>`<button data-action="pieMode" data-i="${i}" aria-pressed="${i===this.pieMode}">${label}</button>`).join('')}</div>`:'';
      let body,meta=null;
      if(!all.length){
        body=`<div class="empty">${icon(k?'pie':'wallet',30)}<b>${k?'该时段暂无调用':isMoney?'暂无可统计的 USD 费用':'该时段暂无 Token 用量'}</b>${isMoney?'<button class="btn" data-action="showTokens">查看 Token 消耗</button>':''}</div>`
      }else if(kind==='rank'){
        body=`<div class="ranking">${all.map((m,i)=>`<div class="rankrow"><span class="place">${pad(i+1)}</span><div class="rankmain"><div><span title="${esc(m.name)}">${esc(m.name)}</span><strong>${num(m.calls)}</strong></div><div class="track"><div style="width:${m.calls/all[0].calls*100}%;background:${m.color}"></div></div></div></div>`).join('')}</div>`;
      }else if(!series.length){
        body='<div class="empty">模型已全部隐藏<button class="btn" data-action="reset" data-k="'+k+'">显示全部模型</button></div>';
      }else if(kind==='pie'){
        let next=0;
        const point=(turn,r)=>[108+r*Math.sin(turn*2*Math.PI),108-r*Math.cos(turn*2*Math.PI)];
        const shapes=[],labels=[];
        for(const m of series){
          if(!(m[field]>0&&total>0))continue;
          const share=m[field]/total,end=next+share;
          const pos=point((next+end)/2,share>.99999?0:66);
          const attrs=`data-index="${m.index}" tabindex="0" role="img" aria-label="${esc(m.name)} ${fmt(m[field])}，${esc(pct(share))}"`;
          if(sliceType==='donut'){
            shapes.push(`<circle ${attrs} cx="108" cy="108" r="83" fill="none" stroke-width="31" stroke="${m.color}" stroke-dasharray="${share*2*Math.PI*83} ${2*Math.PI*83}" stroke-dashoffset="${-next*2*Math.PI*83}" transform="rotate(-90 108 108)"/>`)
          }else{
            const path=share>=.999999999? 'M108 10 A98 98 0 1 1 108 206 A98 98 0 1 1 108 10Z':
              `M108 108 L${point(next,98).join(' ')} A98 98 0 ${share>.5?1:0} 1 ${point(end,98).join(' ')} Z`;
            shapes.push(`<path ${attrs} d="${path}" fill="${m.color}" stroke="var(--card)" stroke-width="${share<.008?.2:1.4}" stroke-linejoin="round"/>`);
            if(share>=.095)labels.push(`<text class="slice-label" text-anchor="middle" x="${pos[0]}" y="${pos[1]+3.7}">${pct(share)}</text>`);
          }
          next=end;
        }
        const center=sliceType==='donut'?`<text class="ringnum" x="108" y="106">${num(total)}</text><text x="108" y="127">调用次数</text>`:'';
        body=total>0?`<div class="ring ${sliceType}" style="height:${h}px"><svg viewBox="0 0 216 216" role="group" aria-label="${k?'调用次数分布':'消耗占比'}">${shapes.join('')}${labels.join('')}${center}</svg></div>`:'<div class="empty">总计为 0，暂无可分配的占比</div>';
      }else{
        const ticks=k?this.a.x:this.a.u, gran=k?this.a.step:this.a.uStep, n=ticks.length;
        const dayMode=gran===86400, key=k?'trend':'spend';
        const sums=ticks.map((_,i)=>series.reduce((v,m)=>kind==='line'?Math.max(v,m[key][i]):v+m[key][i],0));
        const [step,steps]=scale(Math.max(...sums),!isMoney);
        const label=n=>isMoney?moneyTick(n):compact(n);
        const l=Math.max(29,7+Math.max(...Array.from({length:steps+1},(_,i)=>label(i*step).length))*6.9);
        const r=chartW-10, t=14,b=h-34,dx=(r-l)/n;
        const x=i=>l+(i+.5)*dx, y=v=>b-v/(step*steps)*(b-t);
        let svg='';
        for(let i=0;i<=steps;i++)svg+=`<path class="grid" d="M${l} ${y(i*step)} H${r}"/><text x="${l-9}" y="${y(i*step)+4}" text-anchor="end">${label(i*step)}</text>`;
        const labels=Math.min(n,Math.max(2,Math.floor((r-l)/(dayMode?57:56))));
        for(let j=0;j<labels;j++){
          const i=Math.round((n-1)*j/(labels-1||1));
          const stamp=time(ticks[i],dayMode?'day':'hm');
          const xx=Math.max(l+8,Math.min(chartW-20,x(i)));
          svg+=`<path class="grid" d="M${x(i)} ${b}v4"/><text x="${xx}" y="${b+22}" text-anchor="middle">${stamp}</text>`
        }
        const stack=ticks.map(()=>0);
        const bar=Math.max(2,Math.min(66,dx*.77));
        for(const m of series){
          const base=stack.slice();
          const pts=m[key].map((v,i)=>{
            const top=kind==='line'?v:v+stack[i];
            stack[i]=top;
            if(kind==='bar'&&v>0)svg+=`<rect x="${x(i)-bar/2}" y="${y(top)}" width="${bar}" height="${Math.max(.2,y(base[i])-y(top))}" fill="${m.color}"/>`;
            return [x(i),y(top)];
          });
          if(kind!=='bar'){
            if(n===1){
              svg+=`<circle cx="${x(0)}" cy="${y(stack[0])}" r="4" fill="${m.color}"/>`;continue
            }
            const edge=curve(pts);
            const lower=kind==='area'?curve(base.map((v,i)=>[x(i),y(v)]).reverse()).replace(/^M/,'L'):`L${x(n-1)} ${b} L${x(0)} ${b}`;
            svg+=`<path d="${edge} ${lower}Z" fill="${m.color}" fill-opacity="${kind==='area'?.43:.047}"/><path d="${edge}" stroke="${m.color}" stroke-width="${kind==='area'?1.6:2.2}" fill="none" stroke-linecap="round" stroke-linejoin="round"/>`
          }
        }
        meta={ticks,gran,key,n,l,dx,x,y,t,b};
        body=`<svg class="plot" viewBox="0 0 ${chartW} ${h}" style="height:${h}px" role="img" tabindex="0" aria-label="${title||'消耗分布'}，使用左右方向键查看数值">${svg}<g class="crosshair"></g></svg>`;
      }
      const legend=kind==='rank'||!all.length?'':`<div class="legend"><div class="legendList ${pageSize>2?'multi':''}">${pageSeries.map(m=>`<button data-action="series" data-i="${m.index}" data-k="${k}" title="${esc(m.name)} · ${fmt(m[k?'calls':this.a.metric])}" aria-pressed="${!this.hiddenSets[k].has(m.name)}">${dot(m.color)}<span>${esc(m.name)}</span>${kind==='pie'?`<b>${this.hiddenSets[k].has(m.name)||!total?'—':esc(pct(m[field]/total))}</b>`:''}</button>`).join('')}</div>${pages>1?`<div class="pager"><button aria-label="上一页图例" data-action="page" data-i="-1" data-k="${k}" ${page?'':'disabled'}>${icon('up',17)}</button><span>${page+1}/${pages}</span><button aria-label="下一页图例" data-action="page" data-i="1" data-k="${k}" ${page===pages-1?'disabled':''}>${icon('down',17)}</button></div>`:''}</div>`;
      el.innerHTML=`<div class="interior">${title?`<h3>${title}${buttons}</h3>`:''}<div class="figure ${kind}" style="--ph:${h}px">${body}<div class="tip" role="status"></div></div>${legend}</div>`;
      const tip=el.querySelector('.tip'),plot=el.querySelector('.plot'),ring=el.querySelector('.ring');
      const hide=()=>{tip.classList.remove('show');if(plot)plot.querySelector('.crosshair').replaceChildren()};
      const place=(html,fraction)=>{
        this.clearTips();clearTimeout(this.tipTimer);this.tipTimer=setTimeout(()=>this.clearTips(),6500);
        tip.innerHTML=html;tip.classList.add('show');
        tip.style.left=Math.max(0,Math.min(chartW-tip.offsetWidth,(fraction>.5?fraction*chartW-tip.offsetWidth-10:fraction*chartW+10)))+'px';
      };
      if(plot&&meta){
        let curr;
        const show=i=>{
          const {ticks,key,n,x,y,t,b,gran}=meta;
          curr=i=Math.max(0,Math.min(i,n-1));
          const entries=series.filter(m=>m[key][i]>0).sort((a,b)=>b[key][i]-a[key][i]);
          const val=entries.reduce((v,m)=>v+m[key][i],0);
          const detail=entries.slice(0,6).map(m=>`<div>${dot(m.color)}<span>${esc(m.name)}</span><b>${fmt(m[key][i])}</b></div>`).join('');
          const head=`<div><span>${time(ticks[i],gran===86400?'day':'both')}</span><b>${isMoney&&!entries.length?'—':fmt(val)}</b></div>`;
          place(head+detail+(entries.length>6?`另有 ${entries.length-6} 个模型`:''),x(i)/chartW);
          plot.querySelector('.crosshair').innerHTML=`<path d="M${x(i)} ${t} V${b}" stroke="currentColor" stroke-opacity=".6" stroke-dasharray="3 4"/>`+(kind==='line'?entries.map(m=>`<circle cx="${x(i)}" cy="${y(m[key][i])}" r="3.4" fill="${m.color}" stroke="var(--card)" stroke-width="1.5"/>`).join(''):'');
        };
        function move(e){
          const box=plot.getBoundingClientRect();
          show(Math.floor(((e.clientX-box.left)*chartW/box.width-meta.l)/meta.dx))
        }
        plot.addEventListener('pointermove',move);plot.addEventListener('pointerdown',move);
        plot.onpointerleave=e=>{if(e.pointerType==='mouse')hide()};
        plot.onpointercancel=hide;plot.onblur=hide;
        plot.onkeydown=e=>{
          if(e.key==='Escape')hide();
          if(['ArrowLeft','ArrowRight'].includes(e.key)){
            e.preventDefault();show(curr===undefined?0:curr+(e.key==='ArrowLeft'?-1:1))
          }
        };
      }
      if(ring){
        const onSlice=e=>{
          const m=this.a.models[e.target.dataset.index];if(!m)return hide();
          place(`<div>${dot(m.color)}<span>${esc(m.name)}</span><b>${fmt(m[field])}${k?' 次':isMoney?' USD':' Token'}</b></div><div>${k?'调用':'消耗'}占比<b>${esc(pct(m[field]/total))}</b></div>`,.02);
        };

        ring.addEventListener('focusin',onSlice);ring.addEventListener('focusout',hide);
        ring.addEventListener('pointermove',onSlice);ring.addEventListener('pointerdown',onSlice);ring.addEventListener('pointerleave',e=>{if(e.pointerType==='mouse')hide()})
      }
      el.querySelector('.figure').onpointerdown=e=>{if(e.target===e.currentTarget||e.target.closest('.tip'))hide()};
    }
  }
  customElements.define("cpa-model-board",Board);
}
