"""Model with a fake bridge: boards, per-room sensors, learn/fire and the safety gates."""
import os
import tempfile

import control
import infrared
from model import Model

clock = [1000]
control.uptime = lambda: clock[0]
import model as model_module
model_module.uptime = lambda: clock[0]
control.sleep = lambda s: clock.__setitem__(0, clock[0] + s)

RAW = (b'\x28\xa3\x94\x11' + b'\x30\x82\x30\x02' * 32 + b'\x30\x82\x00\x00')
infrared.check(RAW)


class FakeBridge:
    def __init__(self):
        self.live = {'aaaaaaaaaaaa': dict(online=True, t=27.0), 'bbbbbbbbbbbb': dict(online=True, t=21.0)}
        self.sent = []

    def snapshot(self):
        return {k: dict(online=v['online'], info={}) for k, v in self.live.items()}

    def online(self, bid):
        return self.live.get(bid, {}).get('online', False)

    def reading(self, bid):
        b = self.live.get(bid)
        if not b or not b['online'] or b['t'] is None:
            return dict(valid=False, temp_c=None, humidity_pct=None)
        return dict(valid=True, temp_c=b['t'], humidity_pct=50.0, age_s=1)

    def request(self, bid, cmd, payload, timeout):
        self.sent.append((bid, cmd))
        return dict(ok=True)

    def forget(self, bid):
        self.live.pop(bid, None)


def expect_error(fn, *args):
    try:
        fn(*args)
    except ValueError:
        return
    raise AssertionError('accepted: %r' % (args,))


with tempfile.TemporaryDirectory() as tmp:
    os.chdir(tmp)
    bridge = FakeBridge()
    infrared.bridge = bridge
    m = Model(bridge)
    A, B = 'aaaaaaaaaaaa', 'bbbbbbbbbbbb'

    # Boards must be adopted before use; one sensor per room.
    assert {b['id'] for b in m.api('GET', 'boards', {})} == {A, B}
    expect_error(m.api, 'POST', 'rooms', dict(name='Bed', sensor_board=A))
    m.api('POST', 'boards/%s/adopt' % A, dict(name='Bedroom board'))
    m.api('POST', 'boards/%s/adopt' % B, dict(name='Office board'))
    expect_error(m.api, 'POST', 'boards/%s/adopt' % A, dict(name='again'))
    bed = m.api('POST', 'rooms', dict(name='Bed', sensor_board=A))
    expect_error(m.api, 'POST', 'rooms', dict(name='Dup', sensor_board=A))
    office = m.api('POST', 'rooms', dict(name='Office', sensor_board=B))
    assert bed['reading']['temp_c'] == 27.0 and office['reading']['temp_c'] == 21.0
    assert m.api('GET', 'sensor?room_id=%d' % office['id'], {})['temp_c'] == 21.0

    # A device inherits the room's board for IR unless told otherwise.
    ac = m.api('POST', 'devices', dict(room_id=bed['id'], name='AC'))
    assert ac['ir_board'] == A
    expect_error(m.api, 'DELETE', 'boards/%s' % A, {})
    expect_error(m.api, 'DELETE', 'rooms/%d' % bed['id'], {})

    # Learn in two phases, then the frame is stored on the controller.
    infrared.learn = lambda board: RAW
    for label in ('on', 'off'):
        board = m.learn_target(ac['id'], label)
        assert board == A
        m.learn_commit(ac['id'], label, infrared.learn(board))
    expect_error(m.learn_target, ac['id'], 'on')
    dev = m.api('GET', 'devices?room_id=%d' % bed['id'], {})[0]
    assert [c['label'] for c in dev['commands']] == ['on', 'off']
    assert infrared.load(dev['commands'][0]['frame']) == RAW
    m.api('POST', 'devices/%d/commands/on/role' % ac['id'], dict(role='power_on'))
    m.api('POST', 'devices/%d/commands/off/role' % ac['id'], dict(role='power_off'))
    m.api('POST', 'devices/%d/thermal_effect' % ac['id'], dict(effect='cools'))

    # Manual fire goes to the device's IR board.
    sent = []
    infrared.transmit = lambda cmd, d=None: sent.append((d['ir_board'], cmd['label']))
    m.api('POST', 'devices/%d/fire' % ac['id'], dict(label='on'))
    assert sent == [(A, 'on')]
    m.api('POST', 'devices/%d/state' % ac['id'], dict(on=False))

    # Auto control is off by default and after a restart.
    del sent[:]
    for _ in range(3):
        clock[0] += 30
        m.sample()
    assert not sent
    m.api('POST', 'control/enabled', dict(enabled=True))
    m.api('POST', 'rooms/%d/target' % bed['id'], dict(delta=1))  # 23 °C, room is 27 °C
    clock[0] += 400
    m.sample()
    assert sent == [(A, 'on')], sent

    # The office room has its own reading and no devices: nothing is sent for it.
    status = m.api('GET', 'control/status', {})
    assert set(status['rooms']) == {str(bed['id']), str(office['id'])}
    assert status['rooms'][str(bed['id'])]['history_c'][-1] == 27.0

    # An offline IR board is reported without marking the state unknown.
    bridge.live[A]['online'] = False
    s = m.control.state(dev)
    clock[0] += 30
    m.sample()  # the sensor is offline too, so control pauses
    assert s.known
    bridge.live[A]['online'] = True
    bridge.live[A]['t'] = 22.0
    del sent[:]
    clock[0] += 30
    m.sample()

    # Settings persist, but auto control comes back disarmed.
    m2 = Model(bridge)
    assert not m2.data['enabled'] and len(m2.data['boards']) == 2
    assert m2.data['devices'][0]['ir_board'] == A

    # Removing things in order.
    m.api('DELETE', 'devices/%d' % ac['id'], {})
    assert not os.path.exists('ir%d.bin' % dev['commands'][0]['frame'])
    m.api('POST', 'rooms/%d/sensor' % bed['id'], dict(board=None))
    m.api('DELETE', 'boards/%s' % A, {})
    assert A not in {b['id'] for b in m.data['boards']}
    m.api('DELETE', 'rooms/%d' % bed['id'], {})
print('Model scenarios passed')
