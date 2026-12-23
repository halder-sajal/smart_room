"""Record randomized runs of the Python reference controller for the Go golden tests."""
import gzip
import json
import os
import random
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import control  # noqa: E402
import infrared  # noqa: E402

OUT = os.path.join(HERE, '..', '..', 'testdata', 'golden')
STEPS = 4000
FULL_EVERY = 25


def build(rng):
    rooms = [dict(id=1, name='Room 1', enabled=True, target_c=rng.choice([22, 24, 25, 26]),
                  manual_locked=False)]
    if rng.random() < .3:
        rooms.append(dict(id=2, name='Room 2', enabled=True, target_c=rng.choice([20, 23, 26]),
                          manual_locked=False))
    devices = []
    nid = [10]

    def add(effect, commands, room=1):
        nid[0] += 1
        devices.append(dict(id=nid[0], name='%s %d' % (effect, nid[0]), enabled=True, room_id=room,
                            type='', thermal_effect=effect, commands=commands))

    def cmds(kind, speeds=()):
        out = []
        if kind in ('discrete', 'both'):
            out += [dict(label='on', frame=1, role='power_on', level=0, symbols=10),
                    dict(label='off', frame=2, role='power_off', level=0, symbols=10)]
        if kind in ('toggle', 'both'):
            out.append(dict(label='power', frame=3, role='power', level=0, symbols=10))
        if kind == 'on_only':
            out.append(dict(label='on', frame=1, role='power_on', level=0, symbols=10))
        for lv in speeds:
            out.append(dict(label='s%d' % lv, frame=10 + lv, role='speed', level=lv, symbols=10))
        out.append(dict(label='swing', frame=9, role='none', level=0, symbols=10))
        return out

    kinds = ['discrete', 'toggle', 'both', 'discrete', 'on_only']
    if rng.random() < .85:
        add('cools', cmds(rng.choice(kinds)))
    if rng.random() < .6:
        add('circulates', cmds(rng.choice(kinds[:3]), sorted(rng.sample([1, 2, 3], rng.randint(0, 3)))))
    if rng.random() < .35:
        add('heats', cmds(rng.choice(kinds[:3])), room=rng.choice([r['id'] for r in rooms]))
    if rng.random() < .25:
        add('cools', cmds('discrete'))
    if not devices:
        add('cools', cmds('discrete'))
    return dict(rooms=rooms, devices=devices, enabled=rng.random() < .9,
                adaptive=rng.random() < .5, comfort=rng.random() < .5,
                coordinate=rng.random() < .5, eco=rng.random() < .5)


PROFILES = ['good', 'good', 'good', 'slow', 'weak', 'opposite', 'dead', 'ignore_first_on',
            'sticky_off', 'lost_ack']


def run(seed):
    rng = random.Random(seed)
    data = build(rng)
    initial = json.loads(json.dumps(data))
    clock = [1000.0]
    log = []
    tx = []
    fail_at = []
    count = [0]
    ambient = rng.choice([31.0, 33.0, 17.0, 26.0])
    phys = {d['id']: dict(on=False, profile=rng.choice(PROFILES), ons=0, offs=0,
                          rate=rng.uniform(3, 10)) for d in data['devices']}
    flips = []  # (step to revert, kind, ref)

    control.uptime = lambda: clock[0]

    def sleep(s):
        clock[0] += s
    control.sleep = sleep

    def apply(dev, cmd):
        p = phys[dev['id']]
        role = cmd['role']
        if role in ('power_on', 'speed'):
            p['ons'] += role == 'power_on'
            if role == 'power_on' and p['profile'] == 'ignore_first_on' and p['ons'] == 1:
                return
            p['on'] = True
        elif role == 'power_off':
            p['offs'] += 1
            if p['profile'] == 'sticky_off' and p['offs'] % 2 == 1:
                return
            p['on'] = False
        elif role == 'power':
            p['on'] = not p['on']

    def transmit(cmd, d=None):
        i = count[0]
        count[0] += 1
        p = phys[d['id']]
        fail = rng.random() < (.08 if p['profile'] == 'lost_ack' else .004)
        if fail:
            fail_at.append(i)
            if rng.random() < .5:
                apply(d, cmd)  # executed, but the acknowledgement was lost
            raise OSError('simulated IR failure')
        apply(d, cmd)
        tx.append([clock[0], d['id'], cmd['label']])
    infrared.transmit = transmit

    c = control.Controller(log.append)
    temp = rng.uniform(21, 30)
    hum = rng.uniform(35, 80)
    steps = []
    for step in range(STEPS):
        dt = 30 if rng.random() > .005 else rng.choice([60, 90, 200, 600])
        clock[0] += dt
        events = []
        for f in [f for f in flips if f[0] == step]:
            flips.remove(f)
            _, kind, ref = f
            if kind == 'enabled':
                data['enabled'] = True
                events.append(dict(op='enabled', value=True))
            elif kind == 'room':
                ref['enabled'] = True
                events.append(dict(op='room', id=ref['id'], field='enabled', value=True))
            else:
                ref['enabled'] = True
                events.append(dict(op='device', id=ref['id'], field='enabled', value=True))
        r = rng.random()
        if r < .001 and data['enabled']:
            data['enabled'] = False
            flips.append((step + rng.randint(2, 40), 'enabled', None))
            events.append(dict(op='enabled', value=False))
        elif r < .002:
            room = rng.choice(data['rooms'])
            if room['enabled']:
                room['enabled'] = False
                flips.append((step + rng.randint(2, 40), 'room', room))
                events.append(dict(op='room', id=room['id'], field='enabled', value=False))
        elif r < .005:
            room = rng.choice(data['rooms'])
            room['target_c'] = min(32, max(10, room['target_c'] + rng.choice([-1, -.5, .5, 1])))
            events.append(dict(op='room', id=room['id'], field='target_c', value=room['target_c']))
        elif r < .0065:
            key = rng.choice(['adaptive', 'comfort', 'coordinate', 'eco'])
            data[key] = not data[key]
            events.append(dict(op='option', key=key, value=data[key]))
        elif r < .0075:
            dev = rng.choice(data['devices'])
            if dev['enabled']:
                dev['enabled'] = False
                flips.append((step + rng.randint(2, 40), 'device', dev))
                events.append(dict(op='device', id=dev['id'], field='enabled', value=False))
        elif r < .0078:
            dev = rng.choice(data['devices'])
            dev['thermal_effect'] = rng.choice(['none', 'cools', 'heats', 'circulates'])
            events.append(dict(op='device', id=dev['id'], field='thermal_effect', value=dev['thermal_effect']))
        elif r < .0098:
            dev = rng.choice(data['devices'])
            cmd = rng.choice(dev['commands'])
            room = next(x for x in data['rooms'] if x['id'] == dev['room_id'])
            t = round(temp, 2) if rng.random() < .9 else None
            err = ''
            del tx[:]
            before = len(fail_at)
            try:
                c.manual(dev, room, cmd, t, data['enabled'])
            except (OSError, ValueError) as e:
                err = str(e)
            events.append(dict(op='manual', device=dev['id'], label=cmd['label'], temp=t, error=err,
                               tx=list(tx), fail=fail_at[before:], clock=clock[0]))
        elif r < .0118:
            # A person corrects the estimate to the appliance's real state.
            dev = rng.choice(data['devices'])
            on = phys[dev['id']]['on'] if rng.random() < .9 else rng.random() < .5
            t = round(temp, 2) if rng.random() < .9 else None
            c.state(dev).power(on, t, clock[0])
            events.append(dict(op='power', device=dev['id'], on=on, temp=t))

        # Room physics: drift toward ambient plus each appliance's real effect.
        drift = (ambient - temp) * .0025
        for dev in data['devices']:
            p = phys[dev['id']]
            if not p['on']:
                continue
            sign = {'cools': -1, 'heats': 1}.get(dev['thermal_effect'], 0)
            rate = {'good': p['rate'], 'slow': 1.5, 'weak': .4, 'opposite': -2.5,
                    'dead': 0}.get(p['profile'], p['rate'])
            drift += sign * rate / 120
        temp += drift + rng.uniform(-.015, .015)
        if rng.random() < .003:
            temp += rng.choice([-1.5, 1.5])  # exercise the jump filter
        hum = min(95, max(20, hum + rng.uniform(-.4, .4)))
        valid = rng.random() > .01
        reading = dict(valid=valid, temp_c=round(temp, 2) if valid else None,
                       humidity_pct=round(hum, 1) if valid and rng.random() > .05 else None)
        now = clock[0]
        del log[:]
        del tx[:]
        before = len(fail_at)
        c.sample(data, reading, now)
        out = dict(dt=dt, now=now, events=events, reading=reading,
                   fail=fail_at[before:], tx=list(tx), log=list(log), clock=clock[0])
        out['brief'] = [[d['id'], st.on, st.known, st.status, st.speed, st.reason, st.fault, st.cycles]
                        for d in data['devices'] for st in [c.state(d)]]
        if step % FULL_EVERY == 0 or tx or out['fail']:
            out['full'] = dict(views=[c.state(d).view(d, clock[0]) for d in data['devices']],
                               history=c.history, candidate=c.candidate,
                               targets=c.targets)
        steps.append(out)
    return dict(seed=seed, data=initial, steps=steps, fail_indices=fail_at,
                profiles={str(k): v['profile'] for k, v in phys.items()}, ambient=ambient)


def main():
    os.makedirs(OUT, exist_ok=True)
    for seed in range(1, 41):
        result = run(seed)
        path = os.path.join(OUT, 'run%02d.json.gz' % seed)
        with gzip.open(path, 'wt') as f:
            json.dump(result, f, separators=(',', ':'))
        sends = sum(len(s['tx']) for s in result['steps'])
        print(path, 'devices', len(result['data']['devices']), 'sends', sends,
              'failures', len(result['fail_indices']))


if __name__ == '__main__':
    main()
