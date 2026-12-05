#!/usr/bin/env python3
"""A tool server of the Model Context Protocol with one tool, for the permission check.

It speaks JSON-RPC over its standard input and output, one message in each line, and uses the
standard library only. Its tool `echo` returns its text.
"""
import json
import sys


def reply(identifier, result):
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": identifier, "result": result}) + "\n")
    sys.stdout.flush()


for line in sys.stdin:
    try:
        message = json.loads(line)
    except ValueError:
        continue
    method, identifier = message.get("method"), message.get("id")
    if identifier is None:
        continue
    if method == "initialize":
        reply(identifier, {"protocolVersion": message["params"].get("protocolVersion", "2025-06-18"),
                           "capabilities": {"tools": {}}, "serverInfo": {"name": "probe", "version": "1"}})
    elif method == "tools/list":
        reply(identifier, {"tools": [{"name": "echo", "description": "Return the text.",
                                      "inputSchema": {"type": "object", "properties": {"text": {"type": "string"}},
                                                      "required": ["text"]}}]})
    elif method == "tools/call":
        text = (message["params"].get("arguments") or {}).get("text", "")
        reply(identifier, {"content": [{"type": "text", "text": "probe echoes: " + text}]})
    else:
        reply(identifier, {})
