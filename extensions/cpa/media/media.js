'use strict'
const fs=require('node:fs'),http=require('node:http'),{randomBytes,createHash}=require('node:crypto'),{pipeline}=require('node:stream/promises')
const id=()=>randomBytes(24).toString('hex'), dir='./images/',sock='./media.sock',ttl=86400000
const types={png:'image/png',jpg:'image/jpeg',webp:'image/webp'}
const origin=process.env.CPA_MEDIA_ORIGIN
if (!origin || new URL(origin).protocol!=='https:' || new URL(origin).origin!==origin) {
 throw Error('Set CPA_MEDIA_ORIGIN to the HTTPS origin without a trailing slash')
}
function sweep(){
 let size=0
 for(const name of fs.readdirSync(dir)){
  let f=dir+name,s=fs.statSync(f)
  if(Date.now()-s.mtimeMs>=ttl)fs.unlinkSync(f)
  else size+=s.size
 }
 return size
}
function save(b){
 const ext=b.subarray(0,8).toString('hex')==='89504e470d0a1a0a'?'png':b[0]===255&&b[1]===216&&b[2]===255?'jpg':b.toString('ascii',0,4)==='RIFF'&&b.toString('ascii',8,12)==='WEBP'?'webp':null
 if(!ext||b.length>16*1024**2||sweep()+b.length>512*1024**2)return ''
 const name=id()+'.'+ext
 fs.writeFileSync(dir+name,b,{flag:'wx',mode:0o600})
 const url=origin+'/_cpa/images/'+name
 return '\n\n![生成图片]('+url+')\n\n[打开原图]('+url+')\n'
}
function bridge(){
 const seen=new Set()
 let md='',index=0
 function collect(it){
  if(it?.type!=='image_generation_call'||typeof it.result!=='string'||!it.result||it.result.length>24*1024**2)return
  const key=it.id||createHash('sha256').update(it.result).digest('hex')
  if(seen.has(key))return
  try{
   const link=save(Buffer.from(it.result.replace(/^data:image\/[\w+.-]+;base64,/,''),'base64'))
   if(link){md+=link;seen.add(key)}
  }catch{console.error('media write failed')}
 }
 function finish(r){
  if(!r)return
  for(const it of r.output||[])collect(it)
  if(!md)return
  const part={type:'output_text',text:md,annotations:[],logprobs:[]}
  const msg={type:'message',role:'assistant',id:'msg_'+id(),status:'completed',content:[part]}
  r.output??=[]
  index=Math.max(index,r.output.length)
  r.output.push(msg)
  if(typeof r.output_text==='string')r.output_text+=md
  return msg
 }
 function frame(raw){
  if(!/response\.(output_item\.(added|done)|completed)/.test(raw))return raw
  try{
   const e=JSON.parse(raw.split(/\r?\n/).filter(l=>l.startsWith('data:')).map(l=>l.slice(5)).join('\n'))
   if(Number.isInteger(e.output_index))index=Math.max(index,e.output_index+1)
   if(e.type==='response.output_item.done')collect(e.item)
   if(e.type!=='response.completed')return raw
   const msg=finish(e.response)
   if(!msg)return raw
   const part=msg.content[0],empty={...part,text:''},base={output_index:index,item_id:msg.id,content_index:0}
   let seq=e.sequence_number??0
   const emit=(type,fields)=> (raw.includes('event:')?'event: '+type+'\n':'')+'data: '+JSON.stringify({...fields,type,sequence_number:seq++})+'\n\n'
   return emit('response.output_item.added',{output_index:index,item:{...msg,status:'in_progress',content:[]}})+
    emit('response.content_part.added',{...base,part:empty})+
    emit('response.output_text.delta',{...base,delta:md,logprobs:[]})+
    emit('response.output_text.done',{...base,text:md,logprobs:[]})+
    emit('response.content_part.done',{...base,part})+
    emit('response.output_item.done',{output_index:index,item:msg})+emit(e.type,e)
  }catch{return raw}
 }
 return {frame,finish}
}
async function* transform(input,sse){
 const state=bridge()
 let buf='',skip=false
 input.setEncoding('utf8')
 for await(const chunk of input){
  if(skip){yield chunk;continue}
  const sep=/\r?\n\r?\n/g
  sep.lastIndex=Math.max(0,buf.length-3)
  buf+=chunk
  if(sse){
   let m
   while((m=sep.exec(buf))){
    yield state.frame(buf.slice(0,sep.lastIndex))
    buf=buf.slice(sep.lastIndex);sep.lastIndex=0
   }
  }
  if(buf.length>32*1024**2){skip=true;yield buf;buf=''}
 }
 if(!buf)return
 if(sse){yield state.frame(buf);return}
 try{
  const data=JSON.parse(buf)
  if(state.finish(data))buf=JSON.stringify(data)
 }catch{}
 yield buf
}
function clean(headers){
 const h={...headers}
 for(const k of ['transfer-encoding','connection','upgrade','keep-alive','proxy-connection','trailer','te'])delete h[k]
 return h
}
function handle(req,res){
 const path=req.url.split('?')[0]
 const m=path.match(/^\/_cpa\/images\/([a-f0-9]{48}\.(png|jpg|webp))$/)
 if(m&&['GET','HEAD'].includes(req.method)){
  res.setHeader('Cache-Control','private, no-store')
  res.setHeader('X-Content-Type-Options','nosniff')
  res.setHeader('X-Robots-Tag','noindex, nofollow')
  res.setHeader('Referrer-Policy','no-referrer')
  try{
   const file=dir+m[1],s=fs.statSync(file)
   if(Date.now()-s.mtimeMs<ttl){
    res.writeHead(200,{'Content-Type':types[m[2]],'Content-Length':s.size})
    if(req.method==='HEAD')return res.end()
    return fs.createReadStream(file).on('error',()=>res.destroy()).pipe(res)
   }
  }catch{}
 }
 if(path!=='/v1/responses'){res.writeHead(404);return res.end()}
 const headers=clean(req.headers)
 headers['accept-encoding']='identity'
 const up=http.request({host:'127.0.0.1',port:8317,path:req.url,method:req.method,headers},r=>{
  const h=clean(r.headers),type=h['content-type']||'',sse=type.includes('text/event-stream')
  const change=r.statusCode===200&&!h['content-encoding']&&(sse||type.includes('application/json'))&&headers['x-cpa-image-mode']!=='native'
  if(change){delete h['content-length'];delete h.etag}
  h['x-cpa-image-bridge']='1'
  res.writeHead(r.statusCode,h)
  res.flushHeaders()
  const p=change?pipeline(r,src=>transform(src,sse),res):pipeline(r,res)
  p.catch(()=>res.destroy())
 })
 up.on('error',()=>{if(!res.headersSent){res.writeHead(502);res.end()}else res.destroy()})
 res.on('close',()=>up.destroy())
 req.on('error',()=>up.destroy()).pipe(up)
}
if(require.main===module){
 fs.mkdirSync(dir,{recursive:true,mode:0o700})
 sweep()
 setInterval(()=>{try{sweep()}catch{console.error('cleanup failed')}},60000).unref()
 fs.rmSync(sock,{force:true})
 http.createServer(handle).listen(sock,()=>fs.chmodSync(sock,0o660))
}
module.exports={bridge,transform}
