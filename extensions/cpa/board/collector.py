"""Local CPA usage subscriber. Persist aggregate counters without raw keys, prompts or request IDs."""
import datetime as dt
import json
import math
import hashlib
import os
import re
import socket
import sqlite3
import sys
import tempfile
import threading
import time
from collections import OrderedDict
from pathlib import Path

BASE = Path(os.getenv("CPA_BOARD_DIR", "/var/lib/cpa-board"))
DB = BASE / "private" / "hourly.db"
OUT = BASE / "summary" / "board.json"
ONLINE = threading.Event()
FIELDS = "calls errors live known tokens input output cached usd priced".split()
HOUR = 3600
RECENT = OrderedDict()
MODEL = re.compile(r"^[\w.\-:/()\[\]+ ]{1,120}$", re.ASCII)
def safe_model(s):
    if not isinstance(s, str) or not MODEL.fullmatch(s) or "sk-" in s.lower():
        return None
    return s.strip() or None

def connect():
    con = sqlite3.connect(str(DB), timeout=15)
    con.execute("PRAGMA busy_timeout=15000")
    return con

def setup(db):
    with db:
        db.execute("PRAGMA journal_mode=WAL")
        db.execute("CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, val INTEGER)")
        for table in ('series','history'):
            db.execute("CREATE TABLE IF NOT EXISTS "+table+"(at INTEGER, model TEXT, calls INTEGER, errors INTEGER, live INTEGER, known INTEGER, tokens INTEGER, input INTEGER, output INTEGER, cached INTEGER, usd REAL, priced INTEGER, PRIMARY KEY(at,model)) WITHOUT ROWID")
        db.execute("CREATE TABLE IF NOT EXISTS estimates(at INTEGER, model TEXT, calls INTEGER, usd REAL, PRIMARY KEY(at,model)) WITHOUT ROWID")
        db.execute("""CREATE TABLE IF NOT EXISTS by_key(
          kid TEXT,at INTEGER,model TEXT,calls INTEGER,errors INTEGER,live INTEGER,known INTEGER,
          tokens INTEGER,input INTEGER,output INTEGER,cached INTEGER,usd REAL,priced INTEGER,
          estimated INTEGER,estimate_usd REAL,PRIMARY KEY(kid,at,model)) WITHOUT ROWID""")
        db.execute("CREATE INDEX IF NOT EXISTS key_time ON by_key(at)")
        db.execute("INSERT OR IGNORE INTO meta VALUES('key_since',?)",(int(time.time()),))
        db.execute("INSERT OR IGNORE INTO meta VALUES('since',?)", (int(time.time()),))

UPSERT = "INSERT INTO series VALUES(" + ",".join(["?"] * (len(FIELDS)+2)) + ") ON CONFLICT(at,model) DO UPDATE SET " + ",".join(f"{k}={k}+excluded.{k}" for k in FIELDS)

KEY_FIELDS = FIELDS + ['estimated','estimate_usd']
BY_KEY = ("INSERT INTO by_key VALUES(" + ",".join(["?"]*(len(KEY_FIELDS)+3)) +
          ") ON CONFLICT(kid,at,model) DO UPDATE SET " +
          ",".join(f"{k}={k}+excluded.{k}" for k in KEY_FIELDS))

def key_id(event):
    raw = event.get('api_key')
    if not isinstance(raw,str) or not raw.strip():
        return None
    raw = raw.strip()
    # Managed keys use a synthetic principal, legacy keys use their own value.
    if re.fullmatch(r'managed-[0-9a-f]{14}',raw):
        return raw[8:]
    return hashlib.sha256(raw.encode()).hexdigest()[:14]

PRICES = Path('/var/lib/cpa-pricing/prices.json')
CATALOG = {}
STAMP = None
SOURCES = ('OpenRouter','LiteLLM')
ESTIMATE = """INSERT INTO estimates VALUES(?,?,?,?) ON CONFLICT(at,model)
              DO UPDATE SET calls=calls+excluded.calls,usd=usd+excluded.usd"""

def price_for(model):
    key = re.sub(r'\((?:none|minimal|low|medium|high|xhigh|ultra|auto|\d+)\)$','',model.lower()).strip()
    # Prefer an up-to-date feed when the primary has been unavailable for a day.
    now = time.time()
    for source in sorted(SOURCES,key=lambda s: now-CATALOG.get(s,{}).get('updated',0)>86400):
        feed = CATALOG.get(source,{})
        rate = feed.get('models',{}).get(key)
        if rate:
            return dict(rate,source=source,updated=feed['updated'])
    return None

def estimate(rate,inp,out,cached,write=0,image=0,image_cache=0,aggregate=False):
    if not rate or inp+out<=0:
        return None
    # A historical minute with several requests has no per-request context length.
    if not aggregate:
        for tier in rate.get('tiers',[]):
            if inp>tier['above']:
                rate = dict(rate,**tier)
    cached = min(inp,cached)
    write = min(inp-cached,write)
    plain = inp-cached-write
    image_cache = min(cached,image,image_cache)
    image = min(plain,image-image_cache)
    read = rate.get('cache',rate['input'])
    return ((plain-image)*rate['input']+image*rate.get('image_input',rate['input'])
            +(cached-image_cache)*read+image_cache*rate.get('image_cache',read)
            +write*rate.get('write',rate['input'])+out*rate['output'])/1e6

def reload_prices(db,initial=False):
    global CATALOG,STAMP
    try:
        stamp = PRICES.stat().st_mtime_ns
        if STAMP==stamp and not initial:
            return
        with PRICES.open('rb') as fp:
            payload = json.loads(fp.read(8*1024*1024))
        feeds = {}
        for source in SOURCES:
            if source not in payload:
                continue
            feed = payload[source]
            if not 0<int(feed['updated'])<=time.time()+60:
                raise ValueError()
            for rate in feed['models'].values():
                if set(rate)-{'input','output','cache','write','image_input','image_cache','tiers'} or not {'input','output'}<=set(rate):
                    raise ValueError()
                for part in [rate]+rate.get('tiers',[]):
                    if part is not rate and ('above' not in part or set(part)-{'input','output','cache','write','above'}):
                        raise ValueError()
                    if not all(type(v) in (int,float) and 0<=v<=1e9 for k,v in part.items() if k!='tiers'):
                        raise ValueError()
            feeds[source] = dict(models=feed['models'],updated=int(feed['updated']))
        if not feeds:
            raise ValueError()
    except (ValueError,TypeError,KeyError,AttributeError,OSError,OverflowError):
        if initial:
            print("Price cache unavailable",flush=True)
        return
    CATALOG = feeds
    # Only backfill minutes where no reported charges could be counted twice.
    # At runtime skip the active deduplication window.
    end = int(time.time())+(120 if initial else -1920)
    with db:
        rows = db.execute("""SELECT at,model,known,input,output,cached FROM series s
          WHERE at<? AND priced=0 AND known>0 AND known<=calls-errors AND input+output>0
          AND NOT EXISTS(SELECT 1 FROM estimates e WHERE e.at=s.at AND e.model=s.model AND e.calls>0)""",(end,))
        for at,model,count,inp,out,cached in rows:
            money = estimate(price_for(model),inp,out,cached,aggregate=count>1)
            if money is not None:
                db.execute(ESTIMATE,(at,model,count,money))
        for kid,at,model,count,inp,out,cached in db.execute("""
          SELECT kid,at,model,known,input,output,cached FROM by_key
          WHERE at<? AND priced=0 AND estimated=0 AND known>0 AND known<=calls-errors AND input+output>0""",(end,)):
            money=estimate(price_for(model),inp,out,cached,aggregate=count>1)
            if money is not None:
                db.execute("UPDATE by_key SET estimated=?,estimate_usd=? WHERE kid=? AND at=? AND model=?",
                           (count,money,kid,at,model))
    STAMP = stamp


def record(db, o):
    if not isinstance(o,dict) or o.get('generate') is False or (o.get('fail') or {}).get('state_only'):
        return
    model=safe_model(o.get('model'))
    t=o.get('tokens')
    if not model or not isinstance(t,dict):
        return
    now=int(time.time())
    try: epoch=int(dt.datetime.fromisoformat(o['timestamp'].replace("Z","+00:00")).timestamp())
    except (KeyError, ValueError, OverflowError, AttributeError): epoch=now
    if not now-86400 < epoch <= now+60: epoch=now
    def num(k): return max(0,min(int(t.get(k) or 0),10**12))
    inp,out=num('input_tokens'),num('output_tokens')
    cached=min(inp,max(num('cache_read_tokens'),num('cached_tokens')))
    total=num('total_tokens') or inp+out
    write = num('cache_creation_tokens')
    breakdown = o.get("token_breakdown") or {}
    if breakdown.get("quality")=="complete":
        inputs,outputs = breakdown["input"],breakdown["output"]
        inp,out = int(inputs["total_tokens"]),int(outputs["total_tokens"])
        cached,write = int(inputs["cache_read_tokens"]),int(inputs["cache_write_tokens"])
        total = inp+out
    detail=o.get("cost_details") or {}
    price=detail.get("cost")
    ticks=detail.get("cost_in_usd_ticks")
    # A tick is one ten-billionth of one USD. Count only one cost field per event.
    def valid(value):
        return type(value) in (int,float) and 0<=value<1e8 and math.isfinite(value)
    if not valid(price) and type(ticks) is int and 0<=ticks<10**18:
        price=ticks/10_000_000_000
    priced=valid(price)
    error=int(bool(o.get('failed')))
    money = None
    if not priced and not error:
        money = estimate(price_for(model),inp,out,cached,write,num('image_input_tokens'),num('cached_image_tokens'))
    bucket=epoch//60*60
    counter=[1,error,1,int(total>0),total,inp,out,cached,price if priced else 0.,int(priced)]
    # Scheduler retries with the same request id are counted once per model.
    # Keep identifiers in process memory only. No credentials, IPs or prompts on disk.
    key=o.get("request_id") or o.get("execution_id")
    kid=key_id(o)
    ident=(str(key)[:130],model,kid) if key and key!="--------" else None
    while RECENT and (len(RECENT)>16384 or next(iter(RECENT.values()))[0]<now-1800):
        RECENT.popitem(last=False)
    prev=RECENT.get(ident)
    if prev and not prev[2][1]:
        had_price = bool(prev[2][-1])
        if error or (had_price and not priced) or (priced==had_price and total<=prev[2][4]):
            return
        if priced and total<prev[2][4]:
            counter[3:8]=prev[2][3:8]
    with db:
        if prev:
            db.execute(UPSERT,[prev[1],model]+[-x for x in prev[2]])
            if prev[3] is not None:
                db.execute(ESTIMATE,(prev[1],model,-1,-prev[3]))
        if kid:
            if prev:
                db.execute(BY_KEY,[kid,prev[1],model]+[-x for x in prev[2]]+[-int(prev[3] is not None),-(prev[3] or 0.)])
            db.execute(BY_KEY,[kid,bucket,model]+counter+[int(money is not None),money or 0.])
        db.execute(UPSERT,[bucket,model]+counter)
        if money is not None:
            db.execute(ESTIMATE,(bucket,model,1,money))
    if ident:
        RECENT[ident]=(now,bucket,counter,money)
        RECENT.move_to_end(ident)

def snapshot(db):
    now=int(time.time())
    cutoff=now//HOUR*HOUR-31*86400
    since=db.execute("SELECT val FROM meta WHERE key='since'").fetchone()[0]
    query="SELECT CASE WHEN at < ? THEN (at/3600)*3600 ELSE at END AS span,model,"+",".join('SUM('+k+')' for k in FIELDS)+" FROM (SELECT * FROM series UNION ALL SELECT * FROM history) WHERE at>=? GROUP BY span,model HAVING SUM(calls)>0 ORDER BY span,model"
    db.execute("BEGIN")
    with db:
        estimates = list(db.execute("""SELECT CASE WHEN at < ? THEN (at/3600)*3600 ELSE at END AS span,
                    model,SUM(calls),SUM(usd) FROM estimates WHERE at>=? AND calls>0 GROUP BY span,model""",
                    (now-7200,cutoff)))
        rows = list(db.execute(query,(now-7200,cutoff)))
        key_since=db.execute("SELECT val FROM meta WHERE key='key_since'").fetchone()[0]
        per_key={}
        sums=','.join('SUM('+k+')' for k in KEY_FIELDS)
        for kid,span,model,*vals in db.execute(
            "SELECT kid,CASE WHEN at<? THEN (at/3600)*3600 ELSE at END AS span,model,"+sums+
            " FROM by_key WHERE at>=? GROUP BY kid,span,model HAVING SUM(calls)>0 ORDER BY kid,span,model",
            (now-7200,cutoff)):
            group=per_key.setdefault(kid,dict(rows=[],estimates=[]))
            group['rows'].append([span,model]+vals[:-2])
            if vals[-2]>0:
                group['estimates'].append([span,model]+vals[-2:])
    models = {row[1] for row in rows}
    pricing = dict(sources={k:v['updated'] for k,v in CATALOG.items()},
                   rates={m:r for m in models if (r:=price_for(m))})
    data=dict(version=1,byKey=per_key,keySince=key_since,updated=now,since=since,connected=ONLINE.is_set(),
              fields=['at','model']+FIELDS,rows=rows,estimates=estimates,pricing=pricing)
    tmp=None
    try:
        with tempfile.NamedTemporaryFile('w',dir=OUT.parent,delete=False) as fp:
            tmp=fp.name
            json.dump(data,fp,separators=(',',':'),allow_nan=False)
            os.fchmod(fp.fileno(),0o640)
        os.replace(tmp,OUT)
    finally:
        if tmp and os.path.exists(tmp): os.unlink(tmp)

def publish():
    db=connect()
    ONLINE.wait(6)
    last_trim=0
    while True:
        try:
            if time.time()-last_trim>3600:
                with db:
                    for table in ('series','history','estimates','by_key'):
                        db.execute("DELETE FROM "+table+" WHERE at<?",(int(time.time())-32*86400,))
                last_trim=time.time()
            reload_prices(db)
            snapshot(db)
        except Exception as exc: print("Snapshot failed",type(exc).__name__,flush=True)
        time.sleep(15)

def command(sock,*args):
    sock.sendall(b'*%d\r\n'%len(args)+b''.join(b'$%d\r\n'%len(a)+a+b'\r\n' for a in args))

def reply(fp,depth=0):
    line=fp.readline(8192)
    if not line.endswith(b'\r\n') or depth>3: raise ConnectionError()
    if line[:1]==b'*':
        n=int(line[1:])
        if not 0<=n<=16: raise ValueError()
        return [reply(fp,depth+1) for _ in range(n)]
    if line[:1]==b'$':
        n=int(line[1:])
        if not 0<=n<=8388608: raise ValueError()
        data=fp.read(n+2)
        if len(data)!=n+2 or not data.endswith(b'\r\n'): raise ConnectionError()
        return data[:-2]
    return line[:-2]

def subscribe(db,password):
    with socket.create_connection(("127.0.0.1",8317),timeout=8) as sock, sock.makefile("rb") as fp:
        sock.setsockopt(socket.SOL_SOCKET,socket.SO_KEEPALIVE,1)
        for opt,n in [(socket.TCP_KEEPIDLE,30),(socket.TCP_KEEPINTVL,10),(socket.TCP_KEEPCNT,3)]:
            sock.setsockopt(socket.IPPROTO_TCP,opt,n)
        command(sock,b"AUTH",password)
        if reply(fp)!=b"+OK": raise PermissionError()
        command(sock,b"SUBSCRIBE",b"usage")
        if reply(fp)!=[b'subscribe',b'usage',b':1']: raise ConnectionError()
        sock.settimeout(None)
        ONLINE.set()
        print('Usage subscription ready',flush=True)
        while True:
            event=reply(fp)
            if not isinstance(event,list) or len(event)!=3 or event[0]!=b'message':continue
            try: record(db,json.loads(event[2]))
            except (ValueError,TypeError,AttributeError,OverflowError): print("Malformed record ignored",flush=True)

def main():
    db=connect()
    setup(db)
    if '--since' in sys.argv:
        print(db.execute("SELECT val FROM meta WHERE key='since'").fetchone()[0])
        return
    if '--import' in sys.argv:
        rows=json.load(sys.stdin)
        with db:
            db.execute("DELETE FROM history")
            db.executemany("INSERT INTO history VALUES(?,?,?,?,0,0,0,0,0,0,0,0)",rows)
        print("Backfilled",sum(r[2] for r in rows),"requests in",len(rows),"buckets")
        return
    reload_prices(db,initial=True)
    password=os.environ.pop("MANAGEMENT_PASSWORD").encode()
    threading.Thread(target=publish,daemon=True).start()
    while True:
        wait=4
        try: subscribe(db,password)
        except PermissionError: wait=1800
        except Exception as exc: print("Reconnecting",type(exc).__name__,flush=True)
        finally: ONLINE.clear()
        time.sleep(wait)
if __name__=="__main__": main()
