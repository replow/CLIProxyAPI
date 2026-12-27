"""Fetch public price lists without access to CPA secrets or usage records."""
import json
import math
import os
import re
import tempfile
import time
import urllib.request
from pathlib import Path

CACHE = Path("/var/lib/cpa-pricing/prices.json")
URLS = {
    "OpenRouter": "https://openrouter.ai/api/v1/models",
    "LiteLLM": "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json",
}
PROVIDERS = {"openai": ("gpt-", "chatgpt-", "o1", "o3", "o4"),
             "xai": ("grok-",), "anthropic": ("claude-",),
             "google": ("gemini-",), "deepseek": ("deepseek-",),
             "mistralai": ("mistral-", "codestral-", "magistral-"),
             "qwen": ("qwen",), "moonshotai": ("kimi-",)}
ALIASES = {"x-ai": "xai", "gemini": "google", "mistral": "mistralai",
           "moonshot": "moonshotai"}
OR_KEYS = ("prompt", "completion", "input_cache_read", "input_cache_write")
LL_KEYS = ("input_cost_per_token", "output_cost_per_token",
           "cache_read_input_token_cost", "cache_creation_input_token_cost")
FIELDS = ("input", "output", "cache", "write")

def rate(value):
    if isinstance(value, bool):
        raise ValueError()
    n = float(value) * 1_000_000
    if not math.isfinite(n) or not 0 <= n <= 100000:
        raise ValueError()
    return round(n, 10)

def parse(row, router):
    keys = OR_KEYS if router else LL_KEYS
    base = {f: rate(row[k]) for f,k in zip(FIELDS,keys) if row.get(k) is not None}
    if not router and row.get("mode") == "image_generation":
        if row.get("output_cost_per_image_token") is not None:
            base["output"] = rate(row["output_cost_per_image_token"])
            if row.get("input_cost_per_image_token") is not None:
                base["image_input"] = rate(row["input_cost_per_image_token"])
            if row.get("cache_read_input_image_token_cost") is not None:
                base["image_cache"] = rate(row["cache_read_input_image_token_cost"])
        else:
            return None
    if "input" not in base or "output" not in base or not (base["input"] or base["output"]):
        return None
    tiers = []
    if router:
        for item in row.get("overrides") or []:
            if item.get("min_prompt_tokens"):
                tier = {f: rate(item[k]) for f,k in zip(FIELDS,keys) if item.get(k) is not None}
                tiers.append(dict(tier, above=int(item["min_prompt_tokens"])))
    else:
        for key in row:
            match = re.fullmatch(r"input_cost_per_token_above_(\d+)(k?)_tokens",key)
            if match:
                suffix = key[len(keys[0]):]
                tier = {f:rate(row[k+suffix]) for f,k in zip(FIELDS,keys) if row.get(k+suffix) is not None}
                tiers.append(dict(tier, above=int(match[1])*(1000 if match[2] else 1)))
    if tiers:
        base["tiers"] = sorted(tiers,key=lambda item:item["above"])
    return base

def normalize(payload, router):
    models = {}
    rows = ((r["id"], r) for r in payload["data"]) if router else payload.items()
    for model,row in rows:
        if not isinstance(row,dict) or not re.fullmatch(r"[\w.\-:/+]{1,120}",model,re.ASCII):
            continue
        full = model.lower()
        provider, sep, name = full.partition("/")
        if not sep:
            provider, name = row.get("litellm_provider",""), full
        provider = ALIASES.get(provider,provider)
        try:
            price = parse(row["pricing"] if router else row,router)
        except (ValueError,TypeError,KeyError,OverflowError,AttributeError):
            continue
        if not price or not name:
            continue
        if sep:
            models[full] = price
        if provider in PROVIDERS and "/" not in name:
            models[provider+"/"+name] = price
            if name.startswith(PROVIDERS[provider]):
                models[name] = price
    return models

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        raise ValueError("redirect blocked")

def fetch(source):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),NoRedirect())
    with opener.open(URLS[source],timeout=25) as response:
        raw = response.read(16*1024*1024+1)
        if len(raw)>16*1024*1024:
            raise ValueError("oversize catalog")
    return normalize(json.loads(raw),source=="OpenRouter")

def sync(path=CACHE, loader=fetch):
    try:
        data = json.loads(path.read_bytes())
    except (OSError,ValueError):
        data = {}
    success = 0
    for source in URLS:
        try:
            models = loader(source)
            old = data.get(source,{}).get("models",{})
            if len(models)<max(50,len(old)//2):
                raise ValueError("incomplete catalog")
            data[source] = {"updated":int(time.time()), "models":models}
            print(source, len(models), "price entries with aliases",flush=True)
            success += 1
        except Exception as exc:
            print(source, type(exc).__name__, "keeping last valid catalog",flush=True)
    if success:
        with tempfile.NamedTemporaryFile("w",dir=path.parent,delete=False) as f:
            try:
                json.dump(data,f,separators=(",",":"),allow_nan=False)
                f.flush()
                os.fsync(f.fileno())
                os.fchmod(f.fileno(),0o644)
            except Exception:
                os.unlink(f.name)
                raise
        os.replace(f.name,path)
    return success

if __name__=="__main__":
    if not sync():
        raise SystemExit(1)
