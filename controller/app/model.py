"""Rooms, devices, commands and boards. Persisted to settings.json in the state dir."""
import json
import os
import threading
import time
from urllib.parse import unquote

import infrared
import learning
from control import Controller, uptime

OPTIONS = ('adaptive', 'comfort', 'coordinate', 'eco')
ROLES = ('none', 'power', 'power_on', 'power_off', 'speed', 'temp_up', 'temp_down')
EFFECTS = ('none', 'cools', 'heats', 'circulates')
MAX_ITEMS = 64
MAX_COMMANDS = 24
NO_READING = dict(valid=False, temp_c=None, humidity_pct=None)


def flag(x):
    if type(x) is not bool:
        raise ValueError('Expected boolean')
    return x


def name_of(body):
    name = str(body.get('name', '')).strip()
    if not name or len(name.encode()) > 31:
        raise ValueError('Use a name of 1 to 31 bytes')
    return name


class Controls:
    """One controller per room, since each room has its own sensor board."""

    def __init__(self, log):
        self.log = log
        self.rooms = {}

    def room(self, rid):
        if rid not in self.rooms:
            self.rooms[rid] = Controller(self.log)
        return self.rooms[rid]

    def state(self, d):
        return self.room(d['room_id']).state(d)

    @property
    def states(self):
        merged = {}
        for c in self.rooms.values():
            merged.update(c.states)
        return merged

    def forget(self, device_id):
        for c in self.rooms.values():
            c.states.pop(device_id, None)


class Model:
    def __init__(self, bridge=None):
        if os.path.exists('settings.json'):
            with open('settings.json') as f:
                self.data = json.load(f)
        else:
            self.data = dict(rooms=[], devices=[], enabled=False, seq=0)
        self.data.setdefault('boards', [])
        self.bridge = bridge
        self.lock = threading.RLock()
        self.events = []
        self.targets = {}
        self.control = Controls(self.log)
        # Settings from a previous run cannot arm a real transmitter.
        self.data['enabled'] = False
        self.store = learning.Store(self.data, self.control)

    def log(self, message):
        self.events = [(time.time(), message)] + self.events[:49]

    # Readings -----------------------------------------------------------

    def reading(self, room):
        board = room.get('sensor_board')
        if not board or not self.bridge:
            return dict(NO_READING)
        return self.bridge.reading(board)

    def sample(self):
        now = uptime()
        data = self.data
        targets = {}
        for room in data['rooms']:
            sub = dict(data, rooms=[room],
                       devices=[d for d in data['devices'] if d['room_id'] == room['id']])
            c = self.control.room(room['id'])
            c.sample(sub, self.reading(room), now)
            targets.update(c.targets)
        self.targets = targets
        self.store.update(data, now)

    # Lookups ------------------------------------------------------------

    def find(self, key, i, data=None):
        data = data or self.data
        for item in data[key]:
            if item['id'] == i:
                return item
        raise ValueError('Unknown ' + key[:-1])

    def adopted(self, data, board):
        if board is None:
            return None
        if not any(b['id'] == board for b in data['boards']):
            raise ValueError('Add the board first')
        return board

    def board_list(self):
        live = self.bridge.snapshot() if self.bridge else {}
        names = {b['id']: b['name'] for b in self.data['boards']}
        out = []
        for bid in sorted(set(live) | set(names)):
            b = live.get(bid, dict(online=False, info={}))
            out.append(dict(
                id=bid, name=names.get(bid), adopted=bid in names, online=b['online'],
                info=b['info'], reading=self.bridge.reading(bid) if self.bridge else dict(NO_READING),
                sensor_for=[r['id'] for r in self.data['rooms'] if r.get('sensor_board') == bid],
                ir_for=[d['id'] for d in self.data['devices'] if d.get('ir_board') == bid]))
        return out

    def room_view(self, r):
        return dict(r, reading=self.reading(r))

    # Learning (two phases, so the lock is not held while waiting for a remote) --

    def learn_target(self, device_id, label):
        with self.lock:
            d = self.find('devices', device_id)
            room = self.find('rooms', d['room_id'])
            if room['manual_locked'] or not room['enabled'] or not d['enabled']:
                raise ValueError('Manual controls locked or paused')
            self.check_label(d, label)
            if not d.get('ir_board'):
                raise ValueError('Choose an IR board for this device')
            return d['ir_board']

    def check_label(self, d, label):
        if not label or len(label.encode()) > 31:
            raise ValueError('Use a label of 1 to 31 bytes')
        if len(d['commands']) >= MAX_COMMANDS or any(c['label'] == label for c in d['commands']):
            raise ValueError('Duplicate label or command limit')

    def learn_commit(self, device_id, label, raw):
        with self.lock:
            data = json.loads(json.dumps(self.data))
            d = self.find('devices', device_id, data)
            self.check_label(d, label)
            data['seq'] += 1
            infrared.save(data['seq'], raw)
            d['commands'].append(dict(label=label, frame=data['seq'], role='none', level=0,
                                      symbols=len(raw) // 4))
            self.commit(data)
            self.log(d['name'] + ' · learned ' + label)

    # REST ---------------------------------------------------------------

    def api(self, method, url, body):
        with self.lock:
            return self._api(method, url, body)

    def _get(self, url, query):
        data = self.data
        if url == 'sensor':
            return self.reading(self.find('rooms', int(query['room_id'])))
        if url == 'events':
            return dict(events=[dict(message=m, ago_s=max(0, int(time.time() - t)))
                                for t, m in self.events])
        if url == 'control/enabled':
            return dict(enabled=data['enabled'])
        if url == 'control/status':
            now = uptime()
            devices = [self.control.state(d).view(d, now) for d in data['devices']]
            rooms = {}
            for r in data['rooms']:
                c = self.control.room(r['id'])
                rooms[str(r['id'])] = dict(history_c=c.history,
                                           checking_jump=c.candidate is not None)
            return dict(options={k: data.get(k, False) for k in OPTIONS},
                        effective_targets=self.targets, enabled=data['enabled'],
                        rooms=rooms, interval_s=30, devices=devices)
        if url == 'rooms':
            return [self.room_view(r) for r in data['rooms']]
        if url == 'devices':
            if 'room_id' in query:
                return [d for d in data['devices'] if d['room_id'] == int(query['room_id'])]
            return data['devices']
        if url == 'boards':
            return self.board_list()
        raise ValueError('Unknown resource')

    def _api(self, method, url, body):
        path_part, _, qs = url.partition('?')
        query = dict(p.split('=', 1) for p in qs.split('&') if '=' in p)
        path = path_part.strip('/').split('/')
        key = path[0]
        if method == 'GET':
            return self._get(path_part.strip('/'), query)
        if method not in ('POST', 'DELETE'):
            raise ValueError('Unsupported method')
        # Mutate a copy and commit it only after a successful write.
        data = json.loads(json.dumps(self.data))
        reset_id = forget_id = None
        obsolete = []
        history_reset = forget_board = None
        if url == 'control/enabled' and method == 'POST':
            data['enabled'] = flag(body['enabled'])
            result = dict(enabled=data['enabled'])
        elif url == 'control/options' and method == 'POST':
            if len(body) != 1 or next(iter(body)) not in OPTIONS:
                raise ValueError('Choose one control option')
            k = next(iter(body))
            data[k] = flag(body[k])
            result = {k: data[k]}
        elif key == 'boards' and len(path) >= 2:
            bid = path[1]
            known = next((b for b in data['boards'] if b['id'] == bid), None)
            if len(path) == 3 and path[2] == 'identify' and method == 'POST':
                if not self.bridge or not self.bridge.online(bid):
                    raise ValueError('Board offline')
                self.bridge.request(bid, 'identify', {}, timeout=5)
                return dict(ok=True)
            if len(path) == 3 and path[2] == 'adopt' and method == 'POST':
                if known:
                    raise ValueError('Board already added')
                if len(data['boards']) >= MAX_ITEMS:
                    raise ValueError('Board limit reached')
                if not self.bridge or bid not in self.bridge.snapshot():
                    raise ValueError('Unknown board')
                result = dict(id=bid, name=name_of(body))
                data['boards'].append(result)
            elif len(path) == 3 and path[2] == 'name' and method == 'POST' and known:
                known['name'] = name_of(body)
                result = known
            elif len(path) == 2 and method == 'DELETE':
                if known and (any(r.get('sensor_board') == bid for r in data['rooms']) or
                              any(d.get('ir_board') == bid for d in data['devices'])):
                    raise ValueError('Board is in use by a room or device')
                if known:
                    data['boards'].remove(known)
                elif not self.bridge or self.bridge.online(bid):
                    raise ValueError('Board is online')
                result = dict(ok=True)
                forget_board = bid
            else:
                raise ValueError('Unknown operation')
        elif key in ('rooms', 'devices'):
            items = data[key]
            if len(path) == 1 and method == 'POST':
                if len(items) >= MAX_ITEMS:
                    raise ValueError('Item limit reached')
                name = name_of(body)
                data['seq'] += 1
                result = dict(id=data['seq'], name=name, enabled=True)
                if key == 'rooms':
                    sensor = self.adopted(data, body.get('sensor_board') or None)
                    self.sensor_free(data, sensor, None)
                    result.update(target_c=22, manual_locked=False, sensor_board=sensor)
                else:
                    rid = int(body['room_id'])
                    room = self.find('rooms', rid, data)
                    board = self.adopted(data, body.get('ir_board') or room.get('sensor_board'))
                    result.update(room_id=rid, type=str(body.get('type', ''))[:15], commands=[],
                                  thermal_effect='none', ir_board=board)
                items.append(result)
            else:
                i = int(path[1])
                result = self.find(key, i, data)
                room = self.find('rooms', result['room_id'], data) if key == 'devices' else result
                if method == 'DELETE' and len(path) == 2:
                    if key == 'rooms' and any(d['room_id'] == i for d in data['devices']):
                        raise ValueError('Remove the room\'s devices first')
                    if key == 'devices':
                        obsolete.extend(c['frame'] for c in result['commands'])
                        forget_id = i
                    items.remove(result)
                    result = dict(ok=True)
                elif key == 'devices' and len(path) >= 3 and path[2] in ('fire', 'commands'):
                    if self.command(method, path, body, result, room, obsolete):
                        return dict(ok=True)
                elif method != 'POST' or len(path) != 3:
                    raise ValueError('Unsupported operation')
                elif path[2] == 'enabled':
                    result['enabled'] = flag(body['enabled'])
                elif key == 'rooms' and path[2] == 'manual_locked':
                    result['manual_locked'] = flag(body['locked'])
                elif key == 'rooms' and path[2] == 'target':
                    delta = body['delta']
                    if delta not in (-1, 1, -0.5, 0.5):
                        raise ValueError('Invalid step')
                    result['target_c'] = min(32, max(10, result['target_c'] + delta))
                elif key == 'rooms' and path[2] == 'sensor':
                    sensor = self.adopted(data, body.get('board') or None)
                    self.sensor_free(data, sensor, i)
                    if result.get('sensor_board') != sensor:
                        result['sensor_board'] = sensor
                        history_reset = i
                elif key == 'devices' and path[2] == 'ir_board':
                    result['ir_board'] = self.adopted(data, body.get('board') or None)
                elif key == 'devices' and path[2] == 'thermal_effect':
                    if body.get('effect') not in EFFECTS:
                        raise ValueError('Unknown effect')
                    if result['thermal_effect'] != body['effect']:
                        result['thermal_effect'] = body['effect']
                        reset_id = i
                elif key == 'devices' and path[2] == 'reset_learning':
                    reset_id = i
                elif key == 'devices' and path[2] == 'state':
                    temp = self.reading(room)['temp_c']
                    self.control.state(result).power(flag(body['on']), temp, uptime())
                    self.log(result['name'] + ' · estimate corrected')
                    return dict(ok=True)
                else:
                    raise ValueError('Unknown operation')
        else:
            raise ValueError('Unknown operation')
        if reset_id is not None:
            result['generation'] = result.get('generation', 0) + 1
        self.commit(data)
        if reset_id is not None:
            state = self.control.state(result)
            state.clear()
            learning.reset(state)
            self.store.update(data, uptime(), True)
        for number in obsolete:
            infrared.discard(number)
        if forget_id is not None:
            self.control.forget(forget_id)
        if history_reset is not None:
            c = self.control.room(history_reset)
            c.history = []
            c.candidate = None
        if forget_board and self.bridge and not self.bridge.online(forget_board):
            self.bridge.forget(forget_board)
        if not data['enabled']:
            for state in self.control.states.values():
                state.clear()
        self.log('Updated ' + url)
        if key == 'rooms' and 'id' in result:
            return self.room_view(result)
        return result

    def sensor_free(self, data, board, room_id):
        if board and any(r.get('sensor_board') == board and r['id'] != room_id
                         for r in data['rooms']):
            raise ValueError('That board is already the sensor for another room')

    def command(self, method, path, body, d, room, obsolete):
        if room['manual_locked'] or not room['enabled'] or not d['enabled']:
            raise ValueError('Manual controls locked or paused')
        cmds = d['commands']
        op = path[2]
        label = (unquote(path[3]) if op == 'commands' else str(body['label'])).strip()
        cmd = next((c for c in cmds if c['label'] == label), None)
        if cmd is None:
            raise ValueError('Unknown command')
        if op == 'fire' and method == 'POST' and len(path) == 3:
            # Fire against the live device, so the controller sees the same dicts.
            live = self.find('devices', d['id'])
            live_cmd = next(c for c in live['commands'] if c['label'] == label)
            self.control.room(room['id']).manual(live, self.find('rooms', room['id']), live_cmd,
                                                 self.reading(room)['temp_c'], self.data['enabled'])
            return True
        if op == 'commands' and method == 'DELETE' and len(path) == 4:
            obsolete.append(cmd['frame'])
            cmds.remove(cmd)
            return False
        if op == 'commands' and method == 'POST' and len(path) == 5 and path[4] == 'role':
            role = body['role']
            if role not in ROLES:
                raise ValueError('Unknown role')
            level = int(body.get('level', 0)) if role == 'speed' else 0
            if role == 'speed' and level not in (1, 2, 3):
                raise ValueError('Choose speed 1, 2 or 3')
            if role != 'none' and any(c is not cmd and c['role'] == role and c['level'] == level
                                      for c in cmds):
                raise ValueError('That role is already assigned')
            cmd.update(role=role, level=level)
            return False
        raise ValueError('Invalid command')

    def commit(self, data):
        with open('settings.tmp', 'w') as f:
            json.dump(data, f)
        os.replace('settings.tmp', 'settings.json')
        self.data = data
