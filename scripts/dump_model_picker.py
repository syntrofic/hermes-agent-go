"""Capture provider metadata and deterministic picker contracts, offline."""
import asyncio
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from unittest.mock import patch


def blocked(*args,**kwargs):
    raise OSError("offline inventory")


def catalog(inv):
    from agent.model_metadata import DEFAULT_CONTEXT_LENGTHS, _CODEX_OAUTH_CONTEXT_FALLBACK
    from hermes_cli.auth import PROVIDER_REGISTRY
    from hermes_cli.model_switch_providers import _build_curated_lists
    from hermes_cli.models import _PROVIDER_ALIASES, pick_silent_default_model
    from hermes_cli.web_routers import models
    from hermes_cli.model_selection_guards import combined_selection_warning
    ctx=inv.load_picker_context()
    canonical=inv.build_model_options_payload(ctx,include_unconfigured=True)["providers"]
    registry={slug:dict(name=x.name,auth=x.auth_type,env=list(x.api_key_env_vars or []),base=x.inference_base_url,baseenv=x.base_url_env_var) for slug,x in PROVIDER_REGISTRY.items()}
    curated=_build_curated_lists("","","",non_blocking=True)
    # Synthetic key names only activate the built-in static inventory. No
    # provider code can contact a network service or launch a client here.
    env={key:"TESTONLY-inventory-credential-0123456789" for spec in registry.values() if spec["auth"]=="api_key" for key in spec["env"]}
    env.update(OPENROUTER_API_KEY="TESTONLY-inventory-credential-0123456789",OPENAI_API_KEY="TESTONLY-inventory-credential-0123456789")
    with patch.dict(os.environ,env):
        active=inv.build_model_options_payload(ctx)["providers"]
    for item in active:
        if item.get("api_url","").startswith("http://localhost"):
            item.pop("api_url",None)
    defaults={slug:pick_silent_default_model(ids,provider=slug) for slug,ids in curated.items() if ids}
    warnings={}
    for slug,model in [("meta-ai","meta-unit-contributor"),("openrouter","openai/gpt-5.5-pro")]:
        warning=combined_selection_warning(model,provider=slug,base_url="")
        if warning:
            warnings[model]=warning.message
    result=dict(warnings=warnings,canonical=canonical,active=active,registry=registry,curated=curated,aliases=_PROVIDER_ALIASES,defaults=defaults,
                aux=[row["task"] for row in models.get_auxiliary_models()["tasks"]],
                context=DEFAULT_CONTEXT_LENGTHS,codex_context=_CODEX_OAUTH_CONTEXT_FALLBACK)
    assert "TESTONLY" not in json.dumps(result)
    return result


def fixture(inv,root):
    from hermes_cli.web_routers import models
    from hermes_cli import config
    cases=[]
    for cfg,env in [
        ({},{}),
        ({"model":{"provider":"openai-api","default":"gpt-4o","context_length":4444}},{}),
        ({"model":{"provider":"anthropic","default":"claude-sonnet-4-5"}},{"ANTHROPIC_API_KEY":"TESTONLY-anthropic-key-1234567890"}),
        ({"model":{"provider":"openai-api","default":"gpt-4o"}},{"OPENAI_API_KEY":"TESTONLY-openai-key-1234567890"}),
        ({"model":{"provider":"custom:lab-box","default":"unit-b","base_url":"https://unit.invalid/v1"},"custom_providers":[{"name":"Lab Box","base_url":"https://unit.invalid/v1","models":["unit-a","unit-b"]}]},{}),
        ({"model":{"provider":"custom","default":"sample","base_url":"http://127.0.0.1:1/v1"},"auxiliary":{"vision":{"provider":"openai-api","model":"other","reasoning_effort":"high"}}},{}),
        ({"providers":{"private":{"base_url":"https://fixture.invalid/v1","models":["a","b"]}}},{}),
    ]:
        path=root/"config.yaml"
        path.write_text(json.dumps(cfg))
        (root/".env").write_text("".join(f"{k}={v}\n" for k,v in env.items()))
        config.invalidate_env_cache()
        (root/"auth.json").unlink(missing_ok=True)
        with patch.dict(os.environ,env):
            item=dict(config=cfg,env=env,options=asyncio.run(models.get_model_options()),explicit=asyncio.run(models.get_model_options(explicit_only=True)),info=models.get_model_info(),auxiliary=models.get_auxiliary_models(),moa=models.get_moa_models())
            assert "TESTONLY" not in json.dumps(item["options"])
            cases.append(item)
    return cases


def capture_rpc(root):
    from tui_gateway import server
    from gateway import code_skew
    from hermes_cli.observability import shared_metrics_setup
    ops=[
        ("options",{}),
        ("save_key",{}),
        ("save_key",dict(slug="missing",api_key="TESTONLY-unknown")),
        ("save_key",dict(slug="nous",api_key="TESTONLY-ignored")),
        ("disconnect",{}),
        ("disconnect",dict(slug="missing")),
        ("save_key",dict(slug="openai-api",api_key="TESTONLY-unit-key-123456789")),
        ("options",dict(explicit_only=True)),
        ("disconnect",dict(slug="openai-api")),
        ("disconnect",dict(slug="openai-api")),
        ("options",{}),
    ]
    out=[]
    with patch.object(code_skew,"detect_code_skew",lambda:None),patch.object(shared_metrics_setup,"record_provider_setup_done",lambda *a,**kw:None):
        for index,(which,params) in enumerate(ops,1):
            method="model."+which
            result=server._methods[method](index,params)
            assert "TESTONLY" not in json.dumps(result)
            out.append(dict(request=dict(jsonrpc="2.0",id=index,method=method,params=params),response=result))
    return out


if __name__=="__main__":
    output=sys.stdout
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as home:
        root=Path(home,".hermes")
        root.mkdir()
        with patch.dict(os.environ, {"HOME":home,"HERMES_HOME":str(root),"NO_COLOR":"1","TERM":"dumb"},clear=True):
            with patch.object(socket.socket,"connect",blocked),patch("socket.getaddrinfo",blocked),patch("subprocess.Popen",blocked):
                from hermes_cli import inventory as inv
                with patch.object(inv,"_prewarm_pricing_async",lambda *a,**kw:None):
                    result=catalog(inv) if "--catalog" in sys.argv else capture_rpc(root) if "--rpc" in sys.argv else fixture(inv,root)
                    print(json.dumps(result,ensure_ascii=False,indent=2).replace(home,"$HOME"),file=output)
