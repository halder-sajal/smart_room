"""Simulated MiniClimate board for testing the controller without hardware.

Usage: MQTT_PASSWORD=<board password> python3 fake_board.py [board_id] [temp]
Publishes status/info/telemetry like the firmware, answers learn/send/identify.
The room temperature drifts up, and falls while a 'power_on' frame has been sent.
"""
import base64
import json
import os
import random
import struct
import sys
import time

import paho.mqtt.client as mqtt

bid = sys.argv[1] if len(sys.argv) > 1 else 'fa4eb0a2d000'
temp = float(sys.argv[2]) if len(sys.argv) > 2 else 27.0
root = 'mc/' + bid
cooling = False


def frame(seed):
    # NEC-like: 9 ms mark, 4.5 ms space, 32 bits. Symbol word: d0|l0<<15|d1<<16|l1<<31.
    words = [9000 | 1 << 15 | 4500 << 16]
    for i in range(32):
        words.append(560 | 1 << 15 | ((1690 if seed >> i & 1 else 560) << 16))
    words.append(560 | 1 << 15)
    return base64.b64encode(struct.pack('<%dI' % len(words), *words)).decode()


learned = {}


def on_message(c, u, msg):
    global cooling
    leaf = msg.topic.split('/', 2)[2]
    body = json.loads(msg.payload or b'{}')
    rid = body.get('id')
    if leaf == 'cmd/learn':
        time.sleep(1)
        seed = random.getrandbits(32)
        sym = frame(seed)
        learned[sym] = seed
        c.publish(root + '/evt/learned', json.dumps(dict(id=rid, ok=True, carrier=38000, n=34, symbols=sym)), 1)
    elif leaf == 'cmd/send':
        print('IR send', len(base64.b64decode(body['symbols'])) // 4, 'symbols', flush=True)
        cooling = not cooling if os.environ.get('TOGGLE') else cooling
        c.publish(root + '/evt/ack', json.dumps(dict(id=rid, ok=True)), 1)
    elif leaf == 'cmd/identify':
        print('identify', flush=True)
        c.publish(root + '/evt/ack', json.dumps(dict(id=rid, ok=True)), 1)


def on_connect(c, u, f, rc, p):
    c.subscribe(root + '/cmd/#', 1)
    c.publish(root + '/status', 'online', 1, retain=True)
    c.publish(root + '/info', json.dumps(dict(fw='sim', ip='127.0.0.1', rssi=-50, sensor='sht40')), 1, retain=True)


c = mqtt.Client(mqtt.CallbackAPIVersion.VERSION2, client_id=bid)
c.username_pw_set('board', os.environ['MQTT_PASSWORD'])
c.will_set(root + '/status', 'offline', 1, retain=True)
c.on_connect, c.on_message = on_connect, on_message
c.connect(os.environ.get('MQTT_HOST', 'localhost'), 1883, 30)
c.loop_start()
while True:
    temp += (-0.05 if cooling else 0.01) + random.uniform(-0.01, 0.01)
    c.publish(root + '/telemetry', json.dumps(dict(ok=True, t=round(temp, 2), rh=55.0, up=int(time.monotonic()))))
    time.sleep(15)
