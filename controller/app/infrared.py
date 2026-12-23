"""Raw 1 us RMT symbols, stored on the controller and replayed by a board over MQTT."""
import base64
import hashlib
import os

bridge = None  # set by main; tests leave it None and replace transmit()
LEARN_TIMEOUT_S = 15


def check(raw):
    if len(raw) % 4 or not 12 <= len(raw) < 2048:
        raise ValueError('Invalid or truncated IR frame')
    total = 0
    for j in range(0, len(raw), 2):
        ticks = raw[j] | ((raw[j + 1] & 127) << 8)
        if not ticks and j < len(raw) - 2:
            raise ValueError('Unexpected end of frame')
        total += ticks
    if not 2000 <= total < 950000:
        raise ValueError('Invalid frame duration')
    return raw


def save(number, raw):
    with open('frame.tmp', 'wb') as f:
        f.write(hashlib.sha256(raw).digest() + raw)
    os.rename('frame.tmp', 'ir%d.bin' % number)


def load(number):
    with open('ir%d.bin' % number, 'rb') as f:
        blob = f.read(2081)
    if hashlib.sha256(blob[32:]).digest() != blob[:32]:
        raise ValueError('Damaged IR recording')
    return blob[32:]


def discard(number):
    try:
        os.remove('ir%d.bin' % number)
    except OSError:
        pass


def ready(d):
    """Raise before sending if the device's IR board cannot be reached."""
    if bridge is None:
        return
    board = d.get('ir_board')
    if not board:
        raise ValueError('No IR board assigned')
    if not bridge.online(board):
        raise ValueError('IR board offline')


def transmit(cmd, d=None):
    raw = load(cmd['frame'])
    bridge.request(d['ir_board'], 'send',
                   dict(symbols=base64.b64encode(raw).decode(), repeat=1), timeout=5)


def learn(board):
    if not bridge.online(board):
        raise ValueError('IR board offline')
    reply = bridge.request(board, 'learn', dict(timeout_ms=LEARN_TIMEOUT_S * 1000),
                           timeout=LEARN_TIMEOUT_S + 5)
    return check(base64.b64decode(reply['symbols']))
