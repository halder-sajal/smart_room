"""MiniClimate controller: MQTT bridge, 30 s control loop and the web UI on :8080."""
import json
import os
import select
import socket
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import infrared
from bridge import Bridge
from model import Model

WEB = os.path.realpath(os.path.join(os.path.dirname(__file__), 'web'))
TYPES = {'html': 'text/html', 'js': 'application/javascript', 'css': 'text/css'}
ERRORS = (ValueError, TypeError, KeyError, IndexError, AttributeError, StopIteration)


def client_gone(sock):
    """True if the browser closed the request (e.g. the learn dialog was cancelled)."""
    try:
        readable, _, _ = select.select([sock], [], [], 0)
        return bool(readable) and sock.recv(1, socket.MSG_PEEK) == b''
    except OSError:
        return True


class Handler(BaseHTTPRequestHandler):
    model = None
    protocol_version = 'HTTP/1.0'

    def log_message(self, fmt, *args):
        pass

    def send(self, code, mime, payload):
        self.send_response(code)
        self.send_header('Content-Type', mime + '; charset=utf-8')
        self.send_header('Content-Length', str(len(payload)))
        self.send_header('Cache-Control', 'no-store')
        self.end_headers()
        self.wfile.write(payload)

    def static(self):
        name = self.path.split('?')[0].lstrip('/') or 'index.html'
        full = os.path.realpath(os.path.join(WEB, name))
        ext = name.rsplit('.', 1)[-1]
        if not full.startswith(WEB + os.sep) or ext not in TYPES or not os.path.isfile(full):
            return self.send(404, 'text/plain', b'Not found')
        with open(full, 'rb') as f:
            self.send(200, TYPES[ext], f.read())

    def api(self, method):
        code = 200
        try:
            size = int(self.headers.get('Content-Length') or 0)
            if not 0 <= size <= 4096:
                raise ValueError('Invalid request')
            if method == 'POST' and size and self.headers.get('Content-Type') != 'application/json':
                raise ValueError('Expected JSON')
            body = json.loads(self.rfile.read(size)) if size else {}
            if not isinstance(body, dict):
                raise ValueError('Expected a JSON object')
            url = self.path[5:]
            parts = url.split('?')[0].strip('/').split('/')
            if method == 'POST' and len(parts) == 3 and parts[0] == 'devices' and parts[2] == 'learn':
                result = self.learn(int(parts[1]), str(body.get('label', '')).strip())
            else:
                result = self.model.api(method, url, body)
        except (OSError, TimeoutError) as e:
            result, code = dict(error='Board or storage error: %s' % e), 503
        except ERRORS as e:
            result, code = dict(error=str(e) or 'Invalid request'), 400
        if result is None:
            return
        self.send(code, 'application/json', json.dumps(result).encode())

    def learn(self, device_id, label):
        board = self.model.learn_target(device_id, label)
        raw = infrared.learn(board)
        if client_gone(self.connection):
            self.model.log('Scan cancelled · %s discarded' % label)
            return None
        self.model.learn_commit(device_id, label, raw)
        return dict(ok=True)

    def do_GET(self):
        if self.path.startswith('/api/'):
            self.api('GET')
        else:
            self.static()

    def do_POST(self):
        self.api('POST') if self.path.startswith('/api/') else self.send(404, 'text/plain', b'')

    def do_DELETE(self):
        self.api('DELETE') if self.path.startswith('/api/') else self.send(404, 'text/plain', b'')


def control_loop(model):
    while True:
        started = time.monotonic()
        try:
            with model.lock:
                model.sample()
        except Exception as e:  # keep the loop alive; the error shows in activity
            model.log('Control loop error: %s' % e)
        time.sleep(max(1, 30 - (time.monotonic() - started)))


def main():
    state = os.environ.get('STATE_DIR', 'data')
    os.makedirs(state, exist_ok=True)
    os.chdir(state)
    events = []
    bridge = Bridge(os.environ.get('MQTT_HOST', 'localhost'), int(os.environ.get('MQTT_PORT', 1883)),
                    os.environ.get('MQTT_USER', 'controller'), os.environ['MQTT_PASSWORD'],
                    log=lambda m: (print(m, flush=True), events.append(m)))
    infrared.bridge = bridge
    model = Model(bridge)
    for m in events:
        model.log(m)
    bridge.log = lambda m: (print(m, flush=True), model.log(m))
    Handler.model = model
    threading.Thread(target=control_loop, args=(model,), daemon=True).start()
    port = int(os.environ.get('HTTP_PORT', 8080))
    print('Serving on :%d' % port, flush=True)
    ThreadingHTTPServer(('0.0.0.0', port), Handler).serve_forever()


if __name__ == '__main__':
    main()
