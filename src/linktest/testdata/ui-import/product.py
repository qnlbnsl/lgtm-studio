"""Sample order preview. Each launch serves its own managed checkout."""
import os
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


class Orders(BaseHTTPRequestHandler):
    def log_request(self, code='-', size='-'):
        super().log_request(code, size)
        # The client holds stderr until the process exits or readiness expires.
        # Give the shorter fixture wait a record of the last readiness response.
        if self.command == 'HEAD' and self.path == '/' and len(sys.argv) > 1:
            Path(sys.argv[1]).write_text(f'HEAD / returned {code}')

    def do_HEAD(self):
        self.serve_page()

    def do_GET(self):
        self.serve_page()

    def serve_page(self):
        if self.path == '/face':
            body = Path('face').read_bytes()
            mime = 'font/woff2' if body.startswith(b'wOF2') else 'font/ttf'
        elif self.path in ('/', '/button', '/receipt', '/wrong'):
            mime = 'text/html'
            # A second preview can use a different sample theme for visual review.
            html = Path('orders.html').read_text()
            html = html.replace('ORDERS_SOURCE', Path('shop/Orders.jsx').read_text())
            html = html.replace('BUTTON_SOURCE', Path('src/Button.jsx').read_text())
            html = html.replace('CLICK_TARGET', Path('target.txt').read_text().strip())
            html = html.replace('SAMPLE_COLOR', '#e03020' if Path('red').exists() else '#184080')
            body = html.encode()
        else:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header('Content-Type', mime)
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        if self.command != 'HEAD':
            self.wfile.write(body)


ThreadingHTTPServer(('127.0.0.1', int(os.environ['PORT'])), Orders).serve_forever()
