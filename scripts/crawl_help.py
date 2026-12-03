import subprocess, os, re, sys, json
from concurrent.futures import ThreadPoolExecutor
HERMES="/workspace/hermes-go-engineer/oracle/venv/bin/hermes"
COLS=os.environ.get("CRAWL_COLUMNS","100"); OUT=os.environ.get("CRAWL_OUT","golden/cli-help")
env=dict(os.environ, HERMES_HOME="/workspace/hermes-go-engineer/oracle/home", COLUMNS=COLS, NO_COLOR="1")
def run(path):
    try:
        r=subprocess.run([HERMES,*path,"--help"],capture_output=True,text=True,timeout=90,env=env)
        return r.stdout+r.stderr
    except Exception as e: return "ERR %s"%e
def subs(text):
    # find "positional arguments:" block's {a,b} or indented names
    out=[]
    m=re.search(r"\n(?:positional arguments|commands|subcommands):\n(.*?)(?:\n\n|\noptions:|\Z)",text,re.S)
    if not m: return out
    blk=m.group(1)
    for line in blk.split("\n"):
        mm=re.match(r"^    (\w[\w\-]*)(?: \((.*?)\))?(?:\s{2,}|$)",line)
        if mm: out.append(mm.group(1))
    return out
results={}
def crawl(path,depth=0):
    t=run(path); results[" ".join(path)]=t
    if depth>=3: return
    for s in subs(t):
        crawl(path+[s],depth+1)
# top-level
t=run([]); results[""]=t
tops=subs(t)
print(len(tops),tops)
def go(top):
    sub={}
    def c(path,d):
        tt=run(path); sub[" ".join(path)]=tt
        if d>=2: return
        for s in subs(tt): c(path+[s],d+1)
    c([top],0); return sub
with ThreadPoolExecutor(6) as ex:
    for sub in ex.map(go,tops): results.update(sub)
for k,v in results.items():
    fn=("ROOT" if not k else k.replace(" ","__"))+".txt"
    open(OUT+"/"+fn,"w").write(v)
print(len(results))
