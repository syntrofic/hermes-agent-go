"""Offline voice discovery, normalization and delivery fixtures from v0.23.6.

Run <oracle>/bin/python scripts/oracle_tts.py ../src-hermes
"""
import json
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
from unittest.mock import patch


def dump(path, value):
    Path(path).write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n")


def record():
    from tools import tts_tool as tts
    from tools.tts_elevenlabs_voices import FIND_VOICES_SCHEMA
    from speech.synthesis.text_normalize import prepare_spoken_text
    import httpx

    dump("internal/tools/tts_find_voices.json", FIND_VOICES_SCHEMA)
    cases = []
    account = {
        "voices": [
            None, {"name": "Test", "voice_id": "12345678",
                   "labels": {"use case": "story", "age": "old", "accent": "British"},
                   "category": "premade", "description": "   test \n\t audio  ",
                   "rate": 1, "preview_url": "https://example.invalid/demo.mp3"},
            {"name": "Second", "voice_id": "abcdef99", "labels": 2, "gender": "female",
             "description": "文" * 241, "rate": 1.5},
        ],
        "has_more": True,
        "next_page_token": "token=123/",
        "total_count": 11,
    }

    def case(find, *, provider="elevenlabs", key=True, status=200, body=account):
        request = {}
        config = {"provider": provider, "elevenlabs": {"voice_id": "configured9", "base_url": "https://example.invalid/"}}

        def get(url, *, params, headers, timeout):
            assert headers["xi-api-key"] == "TESTONLY" and timeout == 20
            assert url.startswith("https://example.invalid/")
            request["path"] = url.removeprefix("https://example.invalid")
            request["params"] = dict(httpx.QueryParams(params))
            if isinstance(body, str):
                return httpx.Response(status, text=body)
            return httpx.Response(status, json=body)

        with patch.object(httpx, "get", get), patch.object(tts, "_load_tts_config", return_value=config), \
                patch.object(tts, "_resolve_provider_key", return_value="TESTONLY" if key else None):
            result = json.loads(tts.text_to_speech_tool("", find_voices=find))
        cases.append(dict(find=find, provider=provider, key=key, request=request, status=status, body=body, result=result))

    case({}, provider="edge", body={})
    case([], body={})
    case({}, key=False, body={})
    case({"source": "unknown"}, body={})
    case({"page": "-1"}, body={})
    case({"sort": "bad"}, body={})
    case({})
    case({"query": "  hello ", "gender": "FEMALE", "age": "Old", "language": "EN",
          "accent": "British", "use_case": "STORY", "sort": "Trending", "page": "002", "page_size": 500})
    case({"source": "ACCOUNT", "page": "token=123/", "page_size": -1, "query": "张", "sort": "bad"})
    case({"source": "account", "page_size": "bad"}, body={"voices": []})
    case({"page_size": 0}, status=403, body="denied")
    case({}, body="not json")

    cfg = {"provider": "elevenlabs"}
    with patch.object(tts, "_load_tts_config", return_value=cfg), patch.object(tts, "display_hermes_home", return_value="<HOME>"):
        schema = tts._tts_schema_overrides()
    split = []
    for value, size in [
        ("", 8), ("one two. Three and four", 10), ("abcdeff 1 2", 3), ("hello 世界!", 6),
        ("wow!!! test:   etc, what?  yes", 10), ("你好𐀀abcde!", 2), ("  split \t with \n spaces  ", 16),
        ("a,b;c 1 2: 3!?1234", 5),
    ]:
        split.append(dict(text=value, size=size, chunks=tts._split_text_for_tts(value, size)))
    cleaned = []
    for value in [
        "Hello world", "abc <think>secret</think> answer", "### **Title**\n- item 1\n- item 2",
        "see [the docs](https://example.invalid/docs) now", "Hello, 👋 world!", "Try `abc` and ~~old~~",
        "A\n\nparagraph\nwithout punctuation", "Visit https://example.invalid/demo/123 today", "3 kg and 50%",
        "Example:\n```go\ncode\n```\nafter", "![image](path.png) text",
    ]:
        cleaned.append(dict(text=value, output=prepare_spoken_text(value, max_chars=None)))

    dump("testdata/golden/oracle/tts.json", {"voices": cases, "schema": schema, "split": split, "cleaned": cleaned})


if __name__ == "__main__":
    src = Path(sys.argv[1]).resolve()
    sys.path.insert(0, str(src))
    with TemporaryDirectory() as tmp, patch.dict("os.environ", {"HOME": tmp, "HERMES_HOME": tmp, "PATH": "/usr/bin:/bin"}, clear=True):
        record()
