#!/usr/bin/env python3
"""Dev server for the web-mock dashboard. Serves index.html + assets from this directory."""

import argparse
import http.server
import os

ROOT = os.path.dirname(os.path.abspath(__file__))

parser = argparse.ArgumentParser(prog='server.py', description='Dev server for the web-mock dashboard.')
parser.add_argument('--mock', required=True, metavar='FILE', help='JSON filename in web-mock/ directory')
parser.add_argument('--port', type=int, default=5081, metavar='PORT', help='port to listen on (default: 5081)')
args = parser.parse_args()

if not os.path.isfile(os.path.join(ROOT, args.mock)):
    print(f'error: {args.mock} not found in web-mock/')
    raise SystemExit(1)

os.chdir(ROOT)

class Handler(http.server.SimpleHTTPRequestHandler):
    def do_GET(self):
        if self.path == '/mock_state.json':
            self.path = '/' + args.mock
        super().do_GET()

print(f"mock : {args.mock}")
print(f"url  : http://localhost:{args.port}")
print("Press Ctrl+C to stop.")

with http.server.HTTPServer(("", args.port), Handler) as srv:
    srv.serve_forever()
