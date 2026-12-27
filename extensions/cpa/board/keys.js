function CpaKeys(){
 const h=y.createElement, use=y.useState, endpoint='/key-policies'
 const base=Oh(s=>s.apiBase),[preview,generate]=use('')
 const [data,setData]=use(null),[draft,set]=use(null),[secret,show]=use(''),[err,error]=use(''),[wait,busy]=use(false),[needle,search]=use(''),[modelQ,filter]=use(''),[confirm,ask]=use(null),[copied,copy]=use(false)
 const btn=(text,fn,variant='secondary',size='sm',props={})=>h(G,{variant,size,disabled:wait,onClick:fn,...props},text)
 const div=(className,...children)=>h('div',{className},...children)
 const hint=t=>div('hint',t)
 const toggle=(label,checked,onChange,tip)=>h(mT,{label,checked,disabled:wait,onChange,hint:tip})
 const problem=e=>error(e?.response?.data?.error?.message||e?.message||'请求失败')
 async function refresh(){error('');try{const d=await W.get(endpoint,{params:{nameBase:base}})
 const names=r9(base)
 for(const r of Object.values(d.keys)){
   const ref=d.nameRefs?.[r.ID]
   if(r.Legacy&&ref&&names[ref])r.Name=names[ref]
 }
 setData(d)}catch(e){problem(e)}}
 y.useEffect(()=>{refresh()},[base])
 function close(){if(wait)return;show('');generate('');set(null);ask(null);error('');filter('');copy(false)}
 async function save(Action,Rule){
  if(wait)return
  if(Action==='save'||Action==='create'){
   if(!/^\d{1,7}$/.test(String(Rule.RPM||0))||Number(Rule.RPM)>1000000)return error('RPM 必须是 0 到 1,000,000 之间的整数')
   if(!/^\d{1,10}$/.test(String(Rule.TPM||0))||Number(Rule.TPM)>1000000000)return error('TPM 必须是 0 到 1,000,000,000 之间的整数')
   if(!/^(?:\d{1,7}(?:\.\d{0,6})?|\.\d{1,6})$/.test(String(Rule.USD||0))||Number(Rule.USD)>1000000)return error('美元额度为 0 到 1,000,000，最多 6 位小数')
   Rule={...Rule,USD:Number(Rule.USD||0),RPM:Number(Rule.RPM||0),TPM:Number(Rule.TPM||0)}
   if(!Rule.Name.trim())return error('请填写密钥名称')
   if(Rule.Mode==='allow'&&!Rule.Models.length)return error('请至少选择一个允许使用的模型')
  }
  error('');busy(true)
  try{
   const result=await W.post(endpoint,{Action,Rule,...(Action==='create'?{Secret:preview}:{})})
   generate('')
   const ref=data?.nameRefs?.[Rule.ID]
   let failed=false
   if(Action==='save'&&Rule.Legacy&&ref){
     try{Rl.setItem(t9+base,{...r9(base),[ref]:Rule.Name.trim()})}catch{failed=true}
   }
   set(null);ask(null);filter('');if(result.secret)show(result.secret)
   await refresh()
   if(failed)error('服务器已保存，本机名称写入失败。请检查浏览器存储权限。')
  }catch(e){problem(e)}finally{busy(false)}
 }
 const rows=Object.values(data?.keys||{}).map(r=>({...r,Accounts:r.Accounts||[],Models:r.Models||[],Providers:r.Providers||[]})).sort((a,b)=>Number(a.Legacy)-Number(b.Legacy)||a.Name.localeCompare(b.Name,'zh-CN'))
 const list=rows.filter(r=>[r.Name,r.Hint,...r.Providers].join(' ').toLowerCase().includes(needle.trim().toLowerCase()))
 const accounts=data?.accounts||[], uniq=a=>[...new Set(a)].sort(), range=(r,m)=>r.Models.includes(m)===(r.Mode==='allow')
 const pool=r=>accounts.filter(a=>!r.Providers.length||r.Providers.includes(a.Provider))
 const eligible=r=>pool(r).filter(a=>!a.Disabled&&(!r.Accounts.length||r.Accounts.includes(a.ID)))
 const canImage=r=>range(r,'gpt-image-2')&&eligible(r).some(a=>a.Models.includes('gpt-image-2'))
 const scope=r=>[r.Providers.join('、')||'全部提供商',r.Accounts.length===1?accounts.find(a=>a.ID===r.Accounts[0])?.Label||'账号已移除':r.Accounts.length?r.Accounts.length+' 个账号':'全部账号',r.Models.length?(r.Mode==='allow'?'允许 ':'排除 ')+r.Models.length+' 个模型':'全部模型'].join(' · ')
 const edit=r=>{error('');filter('');generate(r.ID?'':y_e());set(r)}
 const patch=obj=>{error('');set({...draft,...obj})}
 const alert=err?div('error-box',err):null
 const controls=(...children)=>h('div',{style:{display:'flex',alignItems:'center',flexWrap:'wrap',gap:8}},...children)
 const footer=(label,fn,danger=false)=>h(y.Fragment,null,btn('取消',close,'secondary','md'),btn(label,fn,danger?'danger':'primary','md',{loading:wait}))
 function tokenStatus(r){
  const pending=data?.tpmPending?.[r.ID]||0,used=data?.tpmUsed?.[r.ID]||0
  return r.TPM>0?'TPM '+used.toLocaleString()+' / '+Number(r.TPM).toLocaleString()+(pending?'（预留 '+pending.toLocaleString()+'）':''):'TPM 不限'
 }
 function dollarStatus(r){
  const spent=data?.usdUsed?.[r.ID]||0,held=data?.usdPending?.[r.ID]||0
  const money=n=>'$'+Number(n).toLocaleString('en-US',{minimumFractionDigits:2,maximumFractionDigits:10})
  if(!Number(r.USD))return spent?'USD 不限 · 已计 '+money(spent):'USD 不限'
  if(data?.usdBlocked)return '美元账本异常，已暂停限额密钥'
  return '已用 '+money(spent)+' / '+money(r.USD)+(held?' · 预留 '+money(held):'')+' · '+(spent>=Number(r.USD)?'额度已用尽':'可用 '+money(Math.max(0,r.USD-spent-held)))
 }
 function row(r,i){
  let tools=[r.RPM>0?'RPM '+(data?.rpmUsed?.[r.ID]||0).toLocaleString()+' / '+r.RPM.toLocaleString():'RPM 不限',tokenStatus(r),dollarStatus(r),r.ChatImage!==false&&canImage(r)&&'聊天生图',r.CodexSearch!==false&&eligible(r).some(a=>a.Provider==='codex')&&'Codex 搜索'].filter(Boolean)
  return h('li',{key:r.ID,className:Q.apiKeyRow},
    h('span',{className:Q.apiKeyIndex},'#',i+1),
    h('div',{style:{minWidth:0,paddingBlock:5,overflowWrap:'anywhere'}},
      div(Q.apiKeyMeta,h('span',{className:Q.apiKeyName,title:r.Name},r.Name),h('span',{className:Q.apiKeyValue},r.Hint)),
      h('div',{className:'hint',style:{marginTop:4,fontSize:12,lineHeight:1.6}},scope(r),tools.length?' · '+tools.join(' · '):'')),
    div(Q.apiKeyActions,toggle(r.Enabled?'启用':'停用',r.Enabled,()=>r.Enabled?ask({r,action:'toggle'}):save('toggle',r)),btn('编辑',()=>edit(r),'ghost'),!r.Legacy&&btn('删除',()=>ask({r,action:'delete'}),'ghost','sm',{className:Q.apiKeyDelete})))
 }
 function editor(r){
  const ps=uniq([...accounts.map(a=>a.Provider),...r.Providers]),aa=pool(r),available=uniq(eligible(r).flatMap(a=>a.Models)),ms=uniq([...available,...r.Models]).filter(m=>m.toLowerCase().includes(modelQ.trim().toLowerCase()))
  function pick(k,id,label){
    const checked=r[k].includes(id)
    return h('label',{key:id,style:{display:'flex',alignItems:'center',gap:8,minWidth:0,fontSize:13,cursor:'pointer'}},
     h('input',{type:'checkbox',checked,disabled:wait,onChange:()=>{
       let next=checked?r[k].filter(v=>v!==id):[...r[k],id]
       if(k==='Providers'&&next.length&&r.Accounts.some(v=>!accounts.some(a=>a.ID===v&&next.includes(a.Provider))))return error('请先取消其他提供商的指定账号。')
       patch({[k]:next})
     }}),h('span',{style:{overflowWrap:'anywhere'}},label))
  }
  const grid=items=>h('div',{style:{display:'grid',gridTemplateColumns:'repeat(auto-fit,minmax(min(215px,100%),1fr))',gap:10,maxHeight:210,overflow:'auto',padding:3}},items)
  return div(q.form,
    h(YP,{label:'密钥名称',value:r.Name,maxLength:60,placeholder:'例如 DSH',onChange:e=>patch({Name:e.target.value})}),
    !r.ID&&div('form-group',h('label',{htmlFor:'new-key-preview'},'API Key'),
     div(Q.apiKeyModalInputRow,h('input',{className:'input',id:'new-key-preview',value:preview,readOnly:true,autoComplete:'off',spellCheck:false,onFocus:e=>e.target.select()}),
     btn('随机生成',()=>generate(y_e()))),hint('sk- 加 32 位随机字母和数字，保存后生效。')),
    div('form-group',h('label',{htmlFor:'key-rpm'},'每分钟请求上限（RPM）'),
     h('input',{className:'input',id:'key-rpm',type:'text',inputMode:'numeric',autoComplete:'off',value:r.RPM??'',placeholder:'0 表示不限',disabled:wait,onChange:e=>patch({RPM:e.target.value})}),
     hint('留空或填 0 表示不限。按此密钥最近 60 秒的请求数计算，所有模型共用额度。超限返回 429。'),
     r.ID&&data?.keys?.[r.ID]?.RPM>0&&hint('最近 60 秒已用 '+(data.rpmUsed?.[r.ID]||0).toLocaleString()+' 次，刷新列表可更新。')),
    div('form-group',h('label',{htmlFor:'key-tpm'},'每分钟 Token 上限（TPM）'),
     h('input',{className:'input',id:'key-tpm',type:'text',inputMode:'numeric',autoComplete:'off',value:r.TPM??'',placeholder:'0 表示不限',disabled:wait,onChange:e=>patch({TPM:e.target.value})}),
     hint('留空或填 0 表示不限。先预留估算输入和请求指定的最大输出，用完按上游总 Token 结算。未指定输出上限时只预留输入，实际消耗可能超出额度。'),
     r.ID&&data?.keys?.[r.ID]?.TPM>0&&hint(tokenStatus(data.keys[r.ID])+' · 刷新列表可更新')),
    div('form-group',h('label',{htmlFor:'key-usd'},'累计使用额度（USD）'),
     h('input',{className:'input',id:'key-usd',type:'text',inputMode:'decimal',autoComplete:'off',value:r.USD??'',placeholder:'0 表示不限',disabled:wait,onChange:e=>patch({USD:e.target.value})}),
     hint('限额期间累计扣费。留空或填 0 暂停限额，已用金额保留。调高总额即可追加额度。'),
     hint('优先采用上游费用，其余按公开价格估算。限额密钥无法使用无报价模型。未限制输出时，实际费用可能超过预留。'),
     r.ID&&hint(dollarStatus(data.keys[r.ID]))),
    h(hT,{title:'密钥设置'},div(q.switchList,
     toggle('启用密钥',r.Enabled,Enabled=>patch({Enabled})),
     toggle('聊天生图',r.ChatImage!==false,ChatImage=>patch({ChatImage}),'允许 Codex 在对话中生成图片。直接调用图片接口仍按模型权限执行。'),
     toggle('Codex 搜索',r.CodexSearch!==false,CodexSearch=>patch({CodexSearch}),'允许在 Codex 对话中使用内置联网搜索。')),
     r.ChatImage!==false&&!canImage(r)&&hint('当前范围未开放 gpt-image-2，聊天生图暂不可用。')),
    h(hT,{title:'提供商'},grid(ps.map(p=>pick('Providers',p,p))),hint('不勾选时使用全部提供商。')),
    h(hT,{title:'使用账号'},grid(uniq([...aa.map(a=>a.ID),...r.Accounts]).map(id=>{let a=aa.find(x=>x.ID===id);return pick('Accounts',id,a?a.Label+' · '+a.Provider+(a.Disabled?'（已停用）':''):'账号已失效，请取消选择')})),hint('不勾选时使用所选提供商的全部可用账号。指定后仅在选中账号间调度。')),
    h(hT,{title:'模型权限'},controls(btn('仅允许指定模型',()=>patch({Mode:'allow'}),r.Mode==='allow'?'primary':'secondary'),btn('排除指定模型',()=>patch({Mode:'deny'}),r.Mode==='deny'?'primary':'secondary')),
     h('input',{type:'search',className:'input',placeholder:'搜索模型',value:modelQ,onChange:e=>filter(e.target.value)}),
     controls(hint('已选 '+r.Models.length+' 项，可用 '+available.filter(m=>range(r,m)).length+' 个模型'),btn('全选结果',()=>patch({Models:uniq([...r.Models,...ms])}),'ghost'),btn('清空',()=>patch({Models:[]}),'ghost')),
     ms.length?grid(ms.map(m=>pick('Models',m,m+(available.includes(m)?'':'（当前不可用）')))):hint('暂无匹配模型')))
 }
 const title=draft?(draft.ID?'编辑 API 密钥':'生成 API 密钥'):secret?'密钥已生成':confirm?.action==='delete'?'删除密钥':'停用密钥'
 const action=draft?footer(draft.ID?'保存':'确认生成',()=>save(draft.ID?'save':'create',draft)):secret?h(y.Fragment,null,btn(copied?'已复制':'复制密钥',async()=>{try{await navigator.clipboard.writeText(secret);copy(true)}catch{error('请选中密钥手动复制')}},'secondary','md'),btn('完成',close,'primary','md')):confirm?footer(confirm.action==='delete'?'删除':'停用',()=>save(confirm.action,confirm.r),true):null
 const open=!!(draft||secret||confirm)
 return div('stack',h(S9,{title:'API 密钥',extra:controls(btn('刷新',refresh,'ghost'),btn('生成密钥',()=>edit({Enabled:true,Name:'',Mode:'allow',Providers:[],Accounts:[],Models:[],ChatImage:true,CodexSearch:true}),'primary'))},
  h(YP,{type:'search',value:needle,placeholder:'搜索密钥名称、尾号或提供商',onChange:e=>search(e.target.value)}),
  !open&&alert,
  list.length?h('ol',{className:Q.apiKeyList},list.map(row)):hint(data?'暂无匹配的密钥':'正在读取密钥…'),
  h('div',{className:'hint',style:{marginTop:16}},'新密钥仅在生成时显示一次。原有密钥可在这里编辑或停用，删除请前往配置管理。')),
  h(qg,{open,title,onClose:close,closeDisabled:wait,width:draft?660:520,footer:action},
   draft?editor(draft):secret?h(YP,{label:'请立即复制并妥善保存，关闭后无法再次查看。',readOnly:true,value:secret,onFocus:e=>e.target.select()}):confirm?'确定'+(confirm.action==='delete'?'永久删除':'停用')+'「'+confirm.r.Name+'」？密钥将立即失效。':null,
   open&&alert))
}
