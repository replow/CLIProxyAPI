"""Extend the built-in management center without editing CPA's auto-updated file."""
import json, os, re, sys, tempfile
from pathlib import Path
ROOT=Path(__file__).resolve().parent

def unique(pattern, text):
    found=list(re.finditer(pattern,text))
    if len(found)!=1: raise ValueError("Incompatible management panel layout")
    return found[0]

def combine(stock):
    route=unique(r'\{path:`/dashboard`,element:\(0,([\w$]+)\.jsx\)\([\w$]+,\{\}\)\}',stock)
    jsx='(0,'+route.group(1)+'.jsx)'
    client=unique(r'getUsage:\(\)=>([\w$]+)\.get\(`/observability/usage/api-keys`',stock).group(1)
    nav=unique(r'\{path:`/`,labelKey:`nav.dashboard`,metaKey:`nav_meta.dashboard`,icon:[\w$]+\.dashboard\}',stock)
    svg=jsx+'("svg",{width:18,height:18,viewBox:"0 0 24 24",fill:"none",stroke:"currentColor",strokeWidth:1.8,strokeLinecap:"round",strokeLinejoin:"round",children:'+jsx+'("path",{d:"M3 3v17a1 1 0 0 0 1 1h17M8 16v-5m5 5V5m5 11V8"})})'
    stock=stock.replace(route[0],route[0]+',{path:"/model-analysis",element:'+jsx+'("cpa-model-board",{})}')
    stock=stock.replace(nav[0],nav[0]+',{path:"/model-analysis",label:"模型调用分析",meta:"消耗分布、调用趋势与排行",icon:'+svg+'}')
    keysvg=svg.replace("M4 3v17a1 1 0 0 0 1 1h17M8 16v-5m5 5V5m5 11V8","M14 10a4 4 0 1 0 0.01 0M11 13l-8 8m2-2 2 2m1-5 2 2M16 8h.01")
    stock=stock.replace(route[0],route[0]+',{path:"/key-manager",element:'+jsx+'(CpaKeys,{})}')
    stock=stock.replace(nav[0],nav[0]+',{path:"/key-manager",label:"API 密钥",meta:"生成密钥与分配模型权限",icon:'+keysvg+'}')
    script=(ROOT/'board.js').read_text().replace("__BOARD_STYLE__",json.dumps((ROOT/'board.css').read_text(),ensure_ascii=False))
    if '</script' in script.lower() or 'customElements.define("cpa-model-board"' not in script: raise ValueError("Unexpected script")
    body='\n;('+script.strip()+')((signal)=>'+client+'.get("/observability/model-board",{signal,timeout:12000}),cpaBoardKeys);\n'
    assert stock.count('i9=48,__e=')==1 and 'function r9(' in stock and 'function y_e()' in stock
    stock=stock.replace('i9=48,__e=','i9=32,__e=')
    keys=(ROOT/'keys.js').read_text()
    keys+="""
async function cpaBoardKeys(signal){
 const base=Oh.getState().apiBase
 const data=await W.get('/key-policies',{params:{nameBase:base},signal,timeout:8000})
 const names=r9(base)
 return Object.values(data.keys).map(r=>{
   const name=(r.Legacy&&names?.[data.nameRefs?.[r.ID]])||r.Name
   return [r.ID.slice(0,14),name+(name.endsWith(r.Hint)?'':' · '+r.Hint)]
 })
}
"""
    assert '</script' not in keys.lower()
    for anchor in ['function S9({title:', 'function YP({label:', 'function qg({open:', 'function mT({label:', 'function hT({title:', 'function G({children:', 'Q.apiKeyRow','q.switchList']:
        if anchor not in stock: raise ValueError('Incompatible CPA components')
    body+='\n;'+keys.strip()+'\n'
    # Define before React mounts, with a closure over the original authenticated HTTP client.
    begin=unique(r'\(0,[\w$]+\.createRoot\)\(document.getElementById\(`root`\)\)\.render\(',stock).start()
    return stock[:begin]+body+stock[begin:]

def run(src,out):
    try:
        page=combine(src.read_text())
        with tempfile.NamedTemporaryFile(mode='w',dir=out.parent,delete=False) as h:
            h.write(page)
            os.fchmod(h.fileno(),0o644)
        os.replace(h.name,out)
        print("CPA board integrated")
    except Exception:
        # Nginx falls through to the original panel on an incompatible update.
        out.unlink(missing_ok=True)
        raise
if __name__=="__main__":
    run(Path(sys.argv[1]),Path(sys.argv[2]))
