"""Pre-subscription counts only. Drop log text after matching routing and status."""
import datetime as dt, glob, sys, re, json, collections
from collector import safe_model
cut=int(sys.argv[1])
start=cut-31*86400
tz=dt.timezone(dt.timedelta(hours=8))
earliest=dt.datetime.fromtimestamp(start,tz).strftime('%Y-%m-%d %H:%M:%S')
ids=collections.OrderedDict()
buckets=collections.defaultdict(lambda:[0,0])
head=re.compile(r'^\[(.{19})\] \[([a-fA-F0-9]{8})\]')
selected=re.compile(r'\] Use (?:OAuth|API Key|APIKey|api key) .*? for model ([^\s]+)')
done=re.compile(r'\[gin_logger.go:\d+\]\s+(\d{3})\s+\|.*\|\s+POST\s+["\x27]/(?:v1/(?:chat/completions|completions|responses|messages|images/(?:generations|edits)|embeddings)|v1beta/models/[^" ]+)(?:[?\s"\x27]|$)')
for name in sorted(glob.glob('/var/lib/cliproxyapi/auth/logs/main*.log')):
    with open(name,'r',errors='replace') as fh:
        for line in fh:
            if len(line)>8192 or line[1:20]<earliest:continue
            m=head.match(line)
            if not m:continue
            ts,rid=m.groups()
            mat=selected.search(line)
            if mat:
                ids[rid]=safe_model(mat.group(1))
                if len(ids)>4096:ids.popitem(last=False)
            elif rid in ids and 'gin_logger.go:' in line:
                mod=ids.pop(rid)
                end=done.search(line)
                if not mod or not end:continue
                epoch=int(dt.datetime.fromisoformat(ts).replace(tzinfo=tz).timestamp())
                if start<=epoch<cut:
                    pair=buckets[epoch//3600*3600,mod]
                    pair[0]+=1
                    pair[1]+=int(int(end.group(1))>=400)
print(json.dumps([[h,m,n,e] for (h,m),(n,e) in buckets.items()]))
