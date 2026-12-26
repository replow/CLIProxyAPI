"""Local CPA usage subscriber. Only hourly model counters are persisted."""
import datetime as dt
import json
import math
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
        db.execute("INSERT OR IGNORE INTO meta VALUES('since',?)", (int(time.time()),))

UPSERT = "INSERT INTO series VALUES(" + ",".join(["?"] * (len(FIELDS)+2)) + ") ON CONFLICT(at,model) DO UPDATE SET " + ",".join(f"{k}={k}+excluded.{k}" for k in FIELDS)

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
    detail=o.get("cost_details") or {}
    price=detail.get("cost")
    ticks=detail.get("cost_in_usd_ticks")
    # A tick is one ten-billionth of one USD. Count only one cost field per event.
    if price is None and isinstance(ticks,int) and ticks>=0:
        price=ticks/10_000_000_000
    priced=isinstance(price,(int,float)) and math.isfinite(price) and 0<=price<1e8
    error=int(bool(o.get('failed')))
    bucket=epoch//60*60
    counter=[1,error,1,int(total>0),total,inp,out,cached,price if priced else 0.,int(priced)]
    # Scheduler retries with the same request id are counted once per model.
    # Keep identifiers in process memory only. No credentials, IPs or prompts on disk.
    key=o.get("request_id") or o.get("execution_id")
    ident=(str(key)[:130],model) if key and key!="--------" else None
    while RECENT and (len(RECENT)>16384 or next(iter(RECENT.values()))[0]<now-1800):
        RECENT.popitem(last=False)
    prev=RECENT.get(ident)
    if prev and not prev[2][1] and (error or total<=prev[2][4]):
        return
    with db:
        if prev:
            db.execute(UPSERT,[prev[1],model]+[-x for x in prev[2]])
        db.execute(UPSERT,[bucket,model]+counter)
    if ident:
        RECENT[ident]=(now,bucket,counter)
        RECENT.move_to_end(ident)

def snapshot(db):
    now=int(time.time())
    cutoff=now//HOUR*HOUR-31*86400
    since=db.execute("SELECT val FROM meta WHERE key='since'").fetchone()[0]
    query="SELECT CASE WHEN at < ? THEN (at/3600)*3600 ELSE at END AS span,model,"+",".join('SUM('+k+')' for k in FIELDS)+" FROM (SELECT * FROM series UNION ALL SELECT * FROM history) WHERE at>=? GROUP BY span,model HAVING SUM(calls)>0 ORDER BY span,model"
    data=dict(version=1,updated=now,since=since,connected=ONLINE.is_set(),
              fields=['at','model']+FIELDS,rows=list(db.execute(query,(now-7200,cutoff))))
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
                    for table in ('series','history'):
                        db.execute("DELETE FROM "+table+" WHERE at<?",(int(time.time())-32*86400,))
                last_trim=time.time()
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
