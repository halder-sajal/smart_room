"""MQTT link to the boards. Topic contract: docs/mqtt.md."""
import json
import re
import threading
import time
import uuid

import paho.mqtt.client as mqtt

BOARD_ID = re.compile(r'[0-9a-f]{12}')
STALE_S = 60  # never act on a reading older than this


class Bridge:
    def __init__(self, host, port, user, password, log=print):
        self.log = log
        self.lock = threading.Lock()
        self.boards = {}
        self.pending = {}
        self.connected = False
        c = self.client = mqtt.Client(mqtt.CallbackAPIVersion.VERSION2,
                                      client_id='miniclimate-controller')
        c.username_pw_set(user, password)
        c.on_connect = self._on_connect
        c.on_disconnect = self._on_disconnect
        c.on_message = self._on_message
        c.reconnect_delay_set(1, 30)
        c.connect_async(host, port, keepalive=30)
        c.loop_start()

    def _on_connect(self, client, userdata, flags, reason, props):
        if reason.is_failure:
            self.log('MQTT connection refused: %s' % reason)
            return
        self.connected = True
        client.subscribe([('mc/+/status', 1), ('mc/+/info', 1),
                          ('mc/+/telemetry', 0), ('mc/+/evt/#', 1)])
        self.log('Connected to MQTT broker')

    def _on_disconnect(self, client, userdata, flags, reason, props):
        if self.connected:
            self.log('MQTT broker disconnected')
        self.connected = False

    def _board(self, bid):
        return self.boards.setdefault(bid, dict(online=False, info={}, telemetry=None,
                                                telemetry_at=None, seen=None))

    def _on_message(self, client, userdata, msg):
        parts = msg.topic.split('/')
        if len(parts) < 3 or parts[0] != 'mc' or not BOARD_ID.fullmatch(parts[1]):
            return
        bid, leaf = parts[1], '/'.join(parts[2:])
        if not msg.payload:  # a cleared retained message
            return
        try:
            body = None if leaf == 'status' else json.loads(msg.payload)
        except ValueError:
            return
        with self.lock:
            b = self._board(bid)
            b['seen'] = time.monotonic()
            if leaf == 'status':
                b['online'] = msg.payload == b'online'
                if not b['online']:
                    b['telemetry'] = None
            elif leaf == 'info' and isinstance(body, dict):
                b['info'] = body
            elif leaf == 'telemetry' and isinstance(body, dict):
                b['online'] = True  # only a live board publishes telemetry
                b['telemetry'] = body
                b['telemetry_at'] = time.monotonic()
            elif leaf in ('evt/ack', 'evt/learned') and isinstance(body, dict):
                slot = self.pending.get(body.get('id'))
                if slot:
                    slot['result'] = body
                    slot['event'].set()

    def online(self, bid):
        with self.lock:
            b = self.boards.get(bid)
            return bool(self.connected and b and b['online'])

    def reading(self, bid):
        """Latest valid SHT40 reading, or valid=False if stale, offline or failed."""
        with self.lock:
            b = self.boards.get(bid)
            t = b and b['telemetry']
            age = time.monotonic() - b['telemetry_at'] if t else None
            ok = (self.connected and b['online'] and t.get('ok') is True
                  and age <= STALE_S and isinstance(t.get('t'), (int, float))
                  and -40 <= t['t'] <= 85) if t else False
            if not ok:
                return dict(valid=False, temp_c=None, humidity_pct=None)
            rh = t.get('rh')
            return dict(valid=True, temp_c=round(t['t'], 2),
                        humidity_pct=round(rh, 1) if isinstance(rh, (int, float)) else None,
                        age_s=int(age))

    def snapshot(self):
        with self.lock:
            return {bid: dict(online=bool(self.connected and b['online']), info=dict(b['info']))
                    for bid, b in self.boards.items()}

    def request(self, bid, command, payload, timeout):
        """Send a command and wait for the board's reply. Raises on failure."""
        # paho would queue the message and deliver it after a reconnect, long after
        # this call gave up. Never let an IR command go out late.
        if not self.connected:
            raise OSError('Not connected to the MQTT broker')
        rid = uuid.uuid4().hex[:16]
        slot = dict(event=threading.Event(), result=None)
        with self.lock:
            self.pending[rid] = slot
        try:
            info = self.client.publish('mc/%s/cmd/%s' % (bid, command),
                                       json.dumps(dict(payload, id=rid)), qos=1)
            if info.rc != mqtt.MQTT_ERR_SUCCESS:
                raise OSError('MQTT publish failed')
            if not slot['event'].wait(timeout):
                raise TimeoutError('No reply from board')
        finally:
            with self.lock:
                self.pending.pop(rid, None)
        result = slot['result']
        if not result.get('ok'):
            raise ValueError('Board error: %s' % result.get('err', 'unknown'))
        return result

    def forget(self, bid):
        """Drop a board and its retained topics, so it only returns if it reconnects."""
        with self.lock:
            self.boards.pop(bid, None)
        for leaf in ('status', 'info'):
            self.client.publish('mc/%s/%s' % (bid, leaf), b'', qos=1, retain=True)
