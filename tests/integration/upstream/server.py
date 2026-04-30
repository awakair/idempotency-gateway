"""
Simple upstream server for integration testing.

Accepts POST requests on any path with body {"key": "<string>"}.
Maintains an in-memory counter per (path, key) pair and returns {"count": <int>}.

Special endpoints:
  GET /health — health check, returns 200
"""

import json
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer


counters: dict[tuple[str, str], int] = {}
lock = threading.Lock()


class Handler(BaseHTTPRequestHandler):
    def _send_json(self, status: int, data: dict, extra_headers: dict | None = None) -> None:
        body = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        if extra_headers:
            for k, v in extra_headers.items():
                self.send_header(k, v)
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/health":
            self._send_json(200, {"status": "ok"})
        else:
            self._send_json(404, {"error": "not found"})

    def do_POST(self):
        length = int(self.headers.get("Content-Length", 0))
        try:
            body = json.loads(self.rfile.read(length))
        except (json.JSONDecodeError, ValueError) as exc:
            self._send_json(400, {"error": f"invalid json: {exc}"})
            return

        key = body.get("key")
        if key is None:
            self._send_json(400, {"error": "missing field: key"})
            return

        counter_key = (self.path, key)
        with lock:
            counters[counter_key] = counters.get(counter_key, 0) + 1
            count = counters[counter_key]

        extra_headers = {"X-Count": f"{count}"}
        for k, v in self.headers.items():
            extra_headers[f"Repeated-{k}"] = v

        self._send_json(200, {"count": count}, extra_headers)


if __name__ == "__main__":
    server = HTTPServer(("0.0.0.0", 8000), Handler)
    print("upstream server listening on :8000", flush=True)
    server.serve_forever()
