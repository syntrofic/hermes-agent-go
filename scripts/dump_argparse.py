#!/usr/bin/env python3
"""Dump the live hermes argparse tree as JSON spec (golden/cli_spec.json)."""
import argparse,json,os,sys
os.environ.setdefault("COLUMNS","100")
from hermes_cli import main as M
parser,subs=M._build_cli_parser()
def enc(v):
    if v is argparse.SUPPRESS: return {"__suppress__":True}
    try: json.dumps(v); return v
    except Exception: return repr(v)
def dump(p,name):
    d={"prog":p.prog,"description":p.description,"epilog":p.epilog,"usage":p.usage,"add_help":p.add_help,"aliases":[],"actions":[],"groups":[],"subparsers":None,"formatter_class":type(p).__name__ and p.formatter_class.__name__,"prefix_chars":p.prefix_chars,"allow_abbrev":p.allow_abbrev,"parser_class":type(p).__name__,"mutex":[{"required":g.required,"actions":[p._actions.index(a) for a in g._group_actions]} for g in p._mutually_exclusive_groups]}
    dflt={}; opaque=[]
    for k,v in p._defaults.items():
        try: json.dumps(v); dflt[k]=v
        except Exception: opaque.append(k)
    d["json_verb"]=getattr(p,"json_verb",None)
    d["defaults"]=dflt; d["defaults_opaque"]=opaque
    gid={}
    for gi,g in enumerate(p._action_groups):
        d["groups"].append({"title":g.title,"description":g.description,"actions":[id(a) for a in g._group_actions] and [p._actions.index(a) for a in g._group_actions]})
    for a in p._actions:
        t=type(a).__name__
        e={"kind":t,"option_strings":a.option_strings,"dest":a.dest,"nargs":a.nargs,"const":enc(a.const),"default":enc(a.default),"type":(a.type.__name__ if callable(a.type) and hasattr(a.type,"__name__") else (repr(a.type) if a.type else None)),"choices":(list(a.choices) if a.choices is not None and not isinstance(a,argparse._SubParsersAction) else None),"required":a.required,"help":enc(a.help),"metavar":enc(a.metavar)}
        if isinstance(a,argparse._SubParsersAction):
            e["title"]=getattr(a,"_title",None); e["parser_map_order"]=list(a.choices.keys())
            helps={ca.dest:ca for ca in a._choices_actions}
            e["choices_help"]=[{"name":ca.dest,"help":enc(ca.help),"metavar":enc(ca.metavar)} for ca in a._choices_actions]
            seen={}
            kids=[]
            for nm,sp in a.choices.items():
                if id(sp) in seen: kids[seen[id(sp)]]["aliases"].append(nm); continue
                seen[id(sp)]=len(kids); k=dump(sp,nm); k["name"]=nm; kids.append(k)
            e["children"]=kids
        d["actions"].append(e)
    return d
spec=dump(parser,"hermes"); spec["name"]="hermes"
json.dump(spec,open("/workspace/hermes-go-engineer/hermes-agent-go/internal/cli/cli_spec.json","w"),indent=1,ensure_ascii=False)
def cnt(d): return 1+sum(cnt(k) for a in d["actions"] for k in a.get("children",[]))
print("parsers",cnt(spec))
