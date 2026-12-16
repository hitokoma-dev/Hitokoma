#!/usr/bin/env python3
"""Stands in for GitHub's releases when the installers are tested: serves the files in a
folder as release TAG's downloads, and sends /releases/latest on to that release, the way
GitHub does. The installers find it through HITOKOMA_REPO_URL.

    python3 scripts/release-server.py dist 8799 v0.0.1
"""

import http.server
import pathlib
import sys

folder, port, tag = pathlib.Path(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
downloads = f"/releases/download/{tag}/"


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.answer(body=True)

    def do_HEAD(self):
        self.answer(body=False)

    def answer(self, body):
        if self.path == "/releases/latest":
            self.send_response(302)
            self.send_header("Location", f"/releases/tag/{tag}")
            self.end_headers()
            return
        if self.path == f"/releases/tag/{tag}":
            self.send_response(200)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        name = self.path[len(downloads) :] if self.path.startswith(downloads) else ""
        file = folder / name
        if not name or "/" in name or ".." in name or not file.is_file():
            self.send_error(404)
            return
        data = file.read_bytes()
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if body:
            self.wfile.write(data)

    def log_message(self, *args):
        pass


http.server.ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
