#!/usr/bin/env python3
"""A local substitute of the model's Messages interface, for checks of the real terminal program.

It uses Python's standard library only and listens on a loopback port. It answers
POST /v1/messages with scripted responses and writes every request that reaches it into a log.
A second listener plays an HTTP proxy that refuses everything and logs the host that was asked
for, so that a request to any other host is seen and never leaves the machine.

A scripted response is a dictionary:
  {"text": "words"}                          plain text
  {"tool": "Bash", "input": {...}}           one tool call (optionally with "text" before it)
  {"tools": [{"name": .., "input": ..}, ..]} several tool calls in one answer
  {"text": .., "pre": 5, "slow": 10}         wait 5 s before the stream, then spread the text over 10 s
  {"error": 500, "body": {...}}              an error of the service

A request counts as a "main" request when it offers at least five tools. Every other request to
/v1/messages (titles, summaries) is an "aux" request and gets a short fixed text, unless a
response was pushed for aux requests.
"""
import argparse
import json
import os
import socket
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Substitute:
    def __init__(self, folder, port=0, proxy_port=0):
        self.folder = folder
        os.makedirs(folder, exist_ok=True)
        self.lock = threading.Lock()
        self.queue, self.aux_queue = [], []
        self.count = 0
        self.requests = []          # summaries, in order of arrival
        self.default = {"text": "DEFAULT-ANSWER"}
        self.log = open(os.path.join(folder, "requests.jsonl"), "a", buffering=1)
        self.proxy_log = open(os.path.join(folder, "proxy.jsonl"), "a", buffering=1)
        owner = self

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, *_):
                pass

            def do_GET(self):
                owner.handle(self, None)

            def do_HEAD(self):
                owner.handle(self, None)

            def do_POST(self):
                length = int(self.headers.get("content-length") or 0)
                owner.handle(self, self.rfile.read(length))

        class Proxy(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def refuse(self):
                owner.proxy_log.write(json.dumps({"t": time.time(), "method": self.command, "target": self.path,
                                                  "host": self.headers.get("host")}) + "\n")
                self.send_response(502)
                self.send_header("content-length", "0")
                self.send_header("connection", "close")
                self.end_headers()

            do_CONNECT = do_GET = do_POST = do_HEAD = do_PUT = refuse

        ThreadingHTTPServer.daemon_threads = True
        self.server = ThreadingHTTPServer(("127.0.0.1", port), Handler)
        self.proxy = ThreadingHTTPServer(("127.0.0.1", proxy_port), Proxy)
        self.port, self.proxy_port = self.server.server_address[1], self.proxy.server_address[1]
        for served in (self.server, self.proxy):
            threading.Thread(target=served.serve_forever, daemon=True).start()

    # -- the script

    def push(self, *responses, aux=False):
        with self.lock:
            (self.aux_queue if aux else self.queue).extend(responses)

    def clear(self):
        with self.lock:
            self.queue.clear()
            self.aux_queue.clear()

    def mains(self):
        with self.lock:
            return [entry for entry in self.requests if entry["kind"] == "main"]

    def body(self, number):
        with open(os.path.join(self.folder, f"req-{number:03d}.json")) as handle:
            return json.load(handle)

    def proxied(self):
        self.proxy_log.flush()
        with open(os.path.join(self.folder, "proxy.jsonl")) as handle:
            return [json.loads(line) for line in handle if line.strip()]

    # -- one request

    def handle(self, request, raw):
        arrived = time.time()
        body = None
        if raw:
            try:
                body = json.loads(raw)
            except ValueError:
                body = {"_unparsed": raw[:2000].decode("utf-8", "replace")}
        path = request.path.split("?")[0]
        kind = "other"
        if request.command == "POST" and path == "/v1/messages":
            kind = "main" if isinstance(body, dict) and len(body.get("tools") or []) >= 5 else "aux"
        elif path.endswith("/count_tokens"):
            kind = "count"
        with self.lock:
            self.count += 1
            number = self.count
            response = None
            if kind == "main":
                response = self.queue.pop(0) if self.queue else dict(self.default, text=f"DEFAULT-ANSWER-{number}")
            elif kind == "aux":
                response = self.aux_queue.pop(0) if self.aux_queue else {"text": "aux"}
            headers = {key.lower(): ("<masked>" if key.lower() in ("x-api-key", "authorization") else value)
                       for key, value in request.headers.items()}
            entry = {"n": number, "t": arrived, "method": request.command, "path": request.path, "kind": kind,
                     "model": body.get("model") if isinstance(body, dict) else None,
                     "stream": body.get("stream") if isinstance(body, dict) else None,
                     "messages": len(body.get("messages") or []) if isinstance(body, dict) else None,
                     "scripted": response, "headers": headers}
            self.requests.append(entry)
            self.log.write(json.dumps(entry) + "\n")
        if body is not None:
            with open(os.path.join(self.folder, f"req-{number:03d}.json"), "w") as handle:
                json.dump(body, handle, indent=1)
        try:
            if kind in ("main", "aux"):
                self.answer(request, body, response, number)
            elif kind == "count":
                self.send_json(request, 200, {"input_tokens": 123})
            else:
                self.send_json(request, 404, {"type": "error", "error": {"type": "not_found_error",
                                                                         "message": "the substitute has no such path"}})
        except (BrokenPipeError, ConnectionResetError, socket.timeout):
            with self.lock:
                self.log.write(json.dumps({"n": number, "t": time.time(), "note": "the program closed the connection"}) + "\n")

    def send_json(self, request, status, value):
        data = json.dumps(value).encode()
        request.send_response(status)
        request.send_header("content-type", "application/json")
        request.send_header("content-length", str(len(data)))
        request.send_header("request-id", "req_substitute")
        request.end_headers()
        if request.command != "HEAD":
            request.wfile.write(data)

    def answer(self, request, body, response, number):
        if "error" in response:
            self.send_json(request, response["error"], response.get("body") or {
                "type": "error", "error": {"type": "api_error", "message": "a scripted error of the substitute"}})
            return
        model = (body or {}).get("model") or "substitute"
        blocks = []
        if response.get("text"):
            blocks.append({"type": "text", "text": response["text"]})
        calls = list(response.get("tools") or [])
        if response.get("tool"):
            calls.append({"name": response["tool"], "input": response.get("input") or {}})
        for index, call in enumerate(calls):
            blocks.append({"type": "tool_use", "id": f"toolu_sub{number:03d}x{index}", "name": call["name"],
                           "input": call.get("input") or {}})
        stop = "tool_use" if calls else "end_turn"
        usage = {"input_tokens": 1000 + number, "output_tokens": 20 + number, "cache_creation_input_tokens": 0,
                 "cache_read_input_tokens": 0}
        message = {"id": f"msg_sub{number:03d}", "type": "message", "role": "assistant", "model": model,
                   "content": [], "stop_reason": None, "stop_sequence": None,
                   "usage": dict(usage, output_tokens=1)}
        if not (body or {}).get("stream"):
            time.sleep(response.get("pre", 0))
            self.send_json(request, 200, dict(message, content=blocks, stop_reason=stop, usage=usage))
            return
        request.send_response(200)
        request.send_header("content-type", "text/event-stream")
        request.send_header("cache-control", "no-cache")
        request.send_header("connection", "close")
        request.send_header("request-id", f"req_sub{number:03d}")
        request.end_headers()
        request.close_connection = True

        def event(name, data):
            request.wfile.write(f"event: {name}\ndata: {json.dumps(data)}\n\n".encode())
            request.wfile.flush()

        event("message_start", {"type": "message_start", "message": message})
        self.pause(event, response.get("pre", 0))
        for index, block in enumerate(blocks):
            if block["type"] == "text":
                event("content_block_start", {"type": "content_block_start", "index": index,
                                              "content_block": {"type": "text", "text": ""}})
                text, slow = block["text"], response.get("slow", 0)
                pieces = [text[i:i + 12] for i in range(0, len(text), 12)] if slow else [text]
                for piece in pieces:
                    event("content_block_delta", {"type": "content_block_delta", "index": index,
                                                  "delta": {"type": "text_delta", "text": piece}})
                    if slow:
                        self.pause(event, slow / len(pieces))
            else:
                event("content_block_start", {"type": "content_block_start", "index": index,
                                              "content_block": dict(block, input={})})
                event("content_block_delta", {"type": "content_block_delta", "index": index,
                                              "delta": {"type": "input_json_delta",
                                                        "partial_json": json.dumps(block["input"])}})
            event("content_block_stop", {"type": "content_block_stop", "index": index})
        self.pause(event, response.get("post", 0))
        event("message_delta", {"type": "message_delta", "delta": {"stop_reason": stop, "stop_sequence": None},
                                "usage": usage})
        event("message_stop", {"type": "message_stop"})

    @staticmethod
    def pause(event, seconds):
        """Wait, and send a ping every second so that a closed connection is noticed."""
        end = time.time() + seconds
        while (left := end - time.time()) > 0:
            time.sleep(min(left, 1.0))
            if end - time.time() > 0:
                event("ping", {"type": "ping"})


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--port", type=int, default=18913)
    parser.add_argument("--proxy-port", type=int, default=18914)
    parser.add_argument("--log", required=True, help="folder for the request log")
    parser.add_argument("--script", help="a JSON file with a list of scripted responses for main requests")
    arguments = parser.parse_args()
    substitute = Substitute(arguments.log, arguments.port, arguments.proxy_port)
    if arguments.script:
        with open(arguments.script) as handle:
            substitute.push(*json.load(handle))
    print(f"substitute on 127.0.0.1:{substitute.port}, refusing proxy on 127.0.0.1:{substitute.proxy_port}", flush=True)
    threading.Event().wait()


if __name__ == "__main__":
    main()
