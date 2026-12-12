"""Static catalogs and offline dashboard route examples from v0.23.6."""
import asyncio
from contextlib import ExitStack
import json
import os
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"])
sys.path.insert(0, str(src))
repo = Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory() as home, ExitStack() as mocks:
    mocks.enter_context(patch.dict(os.environ, {"HOME":home,"HERMES_HOME":home,"NO_COLOR":"1",
        "HERMES_DISABLE_LAZY_INSTALLS":"1","PATH":home},clear=True))
    mocks.enter_context(patch("socket.socket.connect",side_effect=AssertionError("offline")))
    mocks.enter_context(patch("socket.getaddrinfo",side_effect=AssertionError("offline")))
    Path(home,"config.yaml").write_text("web:\n  backend: exa\n")
    from fastapi import HTTPException
    from hermes_cli.web_routers import tools as t
    from hermes_cli import tools_config as tc
    from hermes_cli.web_server_profiles import _TERMINAL_BACKENDS
    from hermes_cli.tools_config_post_setup import _POST_SETUP_AUTH_READY
    mocks.enter_context(patch.dict(tc._POST_SETUP_READY,{key:lambda:False for key in tc._POST_SETUP_READY}))
    mocks.enter_context(patch.dict(_POST_SETUP_AUTH_READY,{key:lambda:False for key in _POST_SETUP_AUTH_READY}))
    mocks.enter_context(patch("terminal_backends.docker.find_docker",return_value=None))
    mocks.enter_context(patch("tools.tool_backend_helpers.has_direct_modal_credentials",return_value=False))
    mocks.enter_context(patch("tools.computer_use.cua_backend_driver.resolve_cua_driver_cmd",return_value=None))
    mocks.enter_context(patch("agent.auxiliary_client.resolve_vision_provider_client",return_value=(None,None)))
    rows=[]
    async def record(method,path,fn,body=None):
        try:
            out = await fn
            status = 200
        except HTTPException as exc:
            out = {"detail":exc.detail}
            status = exc.status_code
        rows.append(dict(method=method,path="/api/tools/"+path,status=status,out=out,
                         body=body.model_dump(exclude_none=True) if body else None))
        return out

    async def main():
        await record("GET","toolsets",t.get_toolsets())
        caps={}
        models={}
        for name in ["web","tts","stt","browser","image_gen","video_gen","computer_use","x_search","terminal","invalid"]:
            matrix=await record("GET","toolsets/"+name+"/config",t.get_toolset_config(name))
            for row in matrix.get("providers",[]):
                if "web_backend" in row:
                    caps[row["web_backend"]]=row["capabilities"]
                if name in ("image_gen","video_gen"):
                    catalog=await t.get_toolset_models(name,row["name"])
                    if catalog.get("plugin"):
                        models.setdefault(name,{})[catalog["plugin"]]={"models":catalog["models"],"default":catalog["default"]}
        await record("GET","terminal/backends",t.get_terminal_backends())
        await record("GET","computer-use/status",t.get_computer_use_status())
        for backend in ("BAD","SSH"):
            b=t.TerminalBackendSelect(backend=backend)
            await record("PUT","terminal/backend",t.select_terminal_backend(b),b)
        await record("GET","terminal/backends",t.get_terminal_backends())
        for name,enabled in [("invalid",True),("stt",False),("terminal",False),("terminal",True)]:
            b=t.ToolsetToggle(enabled=enabled)
            await record("PUT","toolsets/"+name,t.toggle_toolset(name,b),b)
        for values in [{"BAD":"drop","VOICE_TOOLS_OPENAI_KEY":"TESTONLY-do-not-save"},{"VOICE_TOOLS_OPENAI_KEY":"TESTONLY-openai","ELEVENLABS_API_KEY":" "}]:
            b=t.ToolsetEnvUpdate(env=values)
            await record("PUT","toolsets/tts/env",t.save_toolset_env("tts",b),b)
        for name,provider,cap in [
            ("tts","invalid",None),("tts","OpenAI TTS",None),("web","Tavily","search"),
            ("web","Brave Search (Free)","extract"),("web","Exa · Free (keyless)",None),
            ("web","Tavily","other"),("tts","OpenAI TTS","search"),("image_gen","OpenAI",None)]:
            b=t.ToolsetProviderSelect(provider=provider,capability=cap)
            await record("PUT","toolsets/"+name+"/provider",t.select_toolset_provider(name,b),b)
        for name in ("web","tts"):
            await record("GET","toolsets/"+name+"/config",t.get_toolset_config(name))
        for name in ("tts","image_gen","video_gen"):
            await record("GET","toolsets/"+name+"/models",t.get_toolset_models(name))
        for name,model in [("web","a"),("image_gen",""),("image_gen","invalid")]:
            b=t.ToolsetModelSelect(model=model)
            await record("PUT","toolsets/"+name+"/model",t.select_toolset_model(name,b),b)
        if models.get("image_gen",{}).get("openai",{}).get("models"):
            model=models["image_gen"]["openai"]["models"][0]["id"]
            b=t.ToolsetModelSelect(model=model)
            await record("PUT","toolsets/image_gen/model",t.select_toolset_model("image_gen",b),b)
        b=t.ToolsetPostSetup(key="invalid")
        await record("POST","toolsets/tts/post-setup",t.run_toolset_post_setup("tts",b),b)
        return dict(terminal=_TERMINAL_BACKENDS,web=caps,models=models,requirements=tc.TOOLSET_ENV_REQUIREMENTS)
    data=asyncio.run(main())
    (repo/"internal/toolsets/provider_models.json").write_text(json.dumps(data,indent=2,ensure_ascii=False)+"\n")
    (repo/"internal/server/testdata/dashboard_tools.json").write_text(json.dumps(rows,indent=2,ensure_ascii=False)+"\n")
