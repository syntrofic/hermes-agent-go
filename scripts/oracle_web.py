"""Offline provider and page-rendering fixtures, pinned hermes-agent v0.23.6.

Run <oracle>/bin/python scripts/oracle_web.py ../src-hermes
"""
import json
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
from unittest.mock import patch


def record():
    from tools import web_tools_truncate as truncate
    from tools import web_result_cache as cache
    from plugins.web import keyless_mcp as mcp
    from plugins.web.tavily import provider as tavily
    from plugins.web.perplexity import provider as perplexity
    from plugins.web.firecrawl import provider as firecrawl
    from plugins.web.xai.provider import XAIWebSearchProvider as xai

    urls = ["https://1.1.1.1/Bloom-filter/Intro_2", "https://8.8.8.8/intro", "https://9.9.9.9/"]
    data = {"results": [{"url": urls[0], "title": "中文", "snippet": "one", "content": "two"},
                        {"url": urls[1], "snippet": "three"}]}
    search = {}
    for name, fn in [("tavily", tavily._normalize_tavily_search_results), ("perplexity", perplexity._normalize_search_results)]:
        search[name] = {"input": data, "result": fn(data)["data"]["web"]}
    body = {"data": {"web": [{"url": urls[0], "title": "Result", "description": "ok", "siteName": "extra"}]}}
    search["firecrawl"] = {"input": body, "result": firecrawl._extract_web_search_results(body)}
    blocks = "Title: First\nURL: https://1.1.1.1/\nHighlights:\nabc\n世界\nAuthor: B\n---\nTitle: Second\nURL: https://8.8.8.8/"
    exa = {"input": blocks, "result": mcp._parse_exa_search_text(blocks, 10)}
    chunks = [
        "data: " + json.dumps({"result": {"content": [{"text": "A\u2028文\u2029B"}]}}, ensure_ascii=False) + "\r\n\r\n",
        json.dumps({"result": {"content": [{"text": "示例"}]}}),
    ]
    mcp_cases = [{"input": value, "result": mcp._parse_mcp_body(value)} for value in chunks]
    excerpts = []
    for body, path in [("文🙂A" * 12 + "\n" + "b" * 10 + "\ntail", None), ("x\n" * 30, "/tmp/fixture.md")]:
        with patch.object(truncate, "_store_full_text", return_value=path):
            result, _ = truncate._truncate_with_footer(body, urls[0], 32)
        excerpts.append({"input": body, "result": result, "limit": 32, "path": path})
    pages = []
    for value in ["![ Hello ](data:image/png;base64,aabb) test", "![remote](https://1.1.1.1/test.jpg)",
                  "( data:image/jpeg;base64,YWJj )", "data:image/png;base64,AABB=",
                  "SQLite format 3\x00blob", "PK\x03\x04body", "GIF89a", "\x7fELF", "MZ sample", "MM\x00*"]:
        entries = [{"url": urls[0], "title": "", "content": value, "error": None}]
        truncate._truncate_results(entries, 2000, {})
        pages.append({"input": value, "result": truncate._trim_results(entries)[0]})
    digests = [{"url": u, "key": cache._url_digest(u, None, "tavily"), "slug": cache._host_slug(u)} for u in urls]
    xai_cases = []
    for data in [
        {"citations": urls},
        {"output": [{"type": "message", "content": [{"type": "output_text", "text": "Hi [ref]",
                      "annotations": [{"type": "url_citation", "url": urls[0], "start_index": 3, "end_index": 8}]}]}]},
        {"output": [{"type": "message", "content": [{"type": "output_text", "text": 'body {"results":[{"url":"https://1.1.1.1/","title":"test"}]}'}]}]},
    ]:
        xai_cases.append({"input": data, "result": xai._extract_results(data, limit=10)})
    fixtures = dict(search=search, urls=urls, query=perplexity._query_for_urls(urls), mcp=mcp_cases, exa=exa,
                    excerpts=excerpts, pages=pages, digests=digests, xai=xai_cases)
    Path("testdata/golden/oracle/web.json").write_text(json.dumps(fixtures, indent=2, ensure_ascii=False) + "\n")


if __name__ == "__main__":
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    with TemporaryDirectory() as tmp, patch.dict("os.environ", {"HOME": tmp, "HERMES_HOME": tmp, "PATH": "/usr/bin:/bin"}, clear=True), \
            patch("socket.socket.connect", side_effect=AssertionError("offline only")):
        record()
