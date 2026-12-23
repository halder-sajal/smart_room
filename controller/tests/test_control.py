"""Deterministic translations of the original test/control_host.c cases."""
import control
import infrared

now=0
sent=[]
def sleep(seconds):
    global now
    now+=seconds
control.uptime=lambda: now
control.sleep=sleep
infrared.transmit=lambda c,d=None: sent.append((now,c['role'],c['level']))

def reset(effect='cools'):
    global c,d,s,now
    now=1000
    del sent[:]
    c=control.Controller(lambda message: None)
    d=dict(id=1,thermal_effect=effect,name='test',enabled=True,room_id=1,
        commands=[dict(role=r,label=r,level=i) for r,i in (
            ('power_on',0),('power_off',0),('speed',1),('speed',2),('speed',3))])
    s=c.state(d)

def tick(temp,target=25):
    sleep(30)
    c.primary(d,s,temp,target,now)

for direction in (-1,1):
    reset('cools' if direction<0 else 'heats')
    for cycle in range(3):
        for i in range(21):
            temp=25-direction*(20-i)*.05
            tick(temp)
            if i==12:
                assert 3.9<s.eta<4.1
            if not s.on:
                break
        assert i==(18 if cycle==2 else 20) and not s.on
        assert s.early==(cycle==2)
        for j in range(10):
            tick(temp+direction*(.05*(j+1) if j<3 else .18))
        assert s.cycles==cycle+1 and abs(s.rate-6)<.01
    tick(25-direction)
    assert s.learn
    tick(25-direction,25+direction)
    assert not s.learn

reset()
for i in range(66):
    tick(29)
assert len(sent)==2 and s.status=='WARNING' and s.retry==1
reset()
for i in range(13):
    tick(30.6+i*.025,28)
assert s.status=='OPPOSITE' and len(sent)==1
for i in range(1,13):
    tick(30.9-i*.08,28)
assert s.status=='WORKING' and len(sent)==1
reset()
for i in range(13):
    tick(31.4 if i==12 else 30.9,28)
assert s.status=='NO_RESPONSE'
for dropping in (True,False):
    reset()
    for i in range(21):
        tick(29-i*.05,28)
    assert s.check and s.status=='OFF_SETTLING'
    for i in range(1,21):
        tick(28-i*.03 if dropping else 27.5,28)
    if dropping:
        assert s.status=='OFF_RETRYING' and len(sent)==3 and not s.cycles
        for i in range(21,41):
            tick(28-i*.03,28)
        assert s.status=='OFF_WARNING' and len(sent)==3
    else:
        assert s.status=='OFF' and len(sent)==2
reset('circulates')
c.fan(d,s,27,72,now)
assert s.speed==3 and sent[1][0]-sent[0][0]>=.5
c.fan(d,s,27.9,69,now)
assert len(sent)==2
c.fan(d,s,21,50,now)
assert s.on
sleep(300)
c.fan(d,s,21,50,now)
assert not s.on
reset()
data=dict(devices=[d],rooms=[dict(id=1,target_c=25,enabled=True)],enabled=True)
for temp in (25,28):
    sleep(30)
    c.sample(data,dict(valid=True,temp_c=temp),now)
assert c.candidate and not sent
sleep(30)
c.sample(data,dict(valid=True,temp_c=28.1),now)
assert len(sent)==1 and len(c.history)==1
c.sample(data,dict(valid=False),now)
assert not c.history and not s.learn
print('Control scenarios passed')

from forecast import forecast
assert forecast([26-i*.05 for i in range(11)],-1,.5,.18)['minutes']==5
assert forecast([24+i*.05 for i in range(11)],1,.1,.18)['stop']
assert forecast([25]*11,1,.5,0) is None
assert forecast([25+i%2*.5 for i in range(11)],1,.5,0) is None
assert forecast([26-i*.05 for i in range(11)],1,.5,0) is None

reset()
s.cycles=2
s.rest_s=450
s.rebound=9
s.run_s=400
assert s.restart_band()==.75
s.adaptive=True
assert .65<=s.restart_band()<.75
s.eco=True
assert s.restart_band()==.75
tick(25.7)
assert not sent
tick(26)
assert len(sent)==1
assert control.comfort(25,None,True)==25
assert control.comfort(25,110,True)==25
assert control.comfort(25,80,False)==25
assert control.comfort(25,80,True)==24.5
assert control.comfort(25,30,True)==25.25
assert control.comfort(10,90,True)==10

reset()
fan=dict(d)
fan.update(id=2,thermal_effect='circulates')
data=dict(devices=[fan,d],rooms=[dict(id=1,target_c=22,enabled=True)],
          enabled=True,coordinate=True)
def sample(t,h=55):
    sleep(30)
    c.sample(data,dict(valid=True,temp_c=t,humidity_pct=h),now)

sample(22.9)
assert s.on and c.state(fan).speed==2
assert [cmd[1] for cmd in sent]==['power_on','power_on','speed']
for i in range(10):
    sample(22.9-.1*i)
assert not s.on and c.state(fan).speed==1
for i in range(11):
    sample(22)
assert not c.state(fan).on
reset()
heater=dict(d)
heater.update(id=3,room_id=2,thermal_effect='heats')
data['devices']=[d,heater]
data['rooms'].append(dict(id=2,target_c=26,enabled=True))
sample(24)
assert not sent and 'conflict' in s.reason
reset('circulates')
d['commands']=d['commands'][:2]
c.fan(d,s,29,60,now)
assert len(sent)==1 and s.on and s.speed==0

# A lost acknowledgement cannot be distinguished from a successful toggle.
reset()
data=dict(devices=[d],rooms=[dict(id=1,target_c=25,enabled=True)],enabled=True)
def lost(cmd,d=None):
    sent.append(cmd['role'])
    raise OSError(5)
real=infrared.transmit
infrared.transmit=lost
for i in range(15):
    sample(28)
assert sent==['power_on'] and s.fault and not s.known
infrared.transmit=real
s.power(False,28,now)
sample(28)
assert s.on and not s.fault
reset()
data['devices']=[d]
d['commands']=[dict(role='power',label='p',level=0)]
sample(28)
assert not sent
s.power(False,28,now)
for i in range(65):
    sample(28)
assert len(sent)==1 and s.status=='WARNING'
reset()
second=dict(d)
second['id']=2
data['devices']=[d,second]
for i in range(65):
    sample(28)
assert len(sent)==2 and not s.retry and not s.learn and not s.forecast
print('Coordination and IR fault scenarios passed')

from usage import Usage
usage=Usage()
usage.record(0,False)
usage.record(30,False,True,True)
usage.record(60,True,False)
usage.record(86410,True)
assert usage.previous==dict(runtime_s=86370,starts=1,outside_s=30,observed_s=60)
assert usage.totals()['runtime_s']==10
reset('circulates')
data=dict(devices=[d],rooms=[dict(id=1,enabled=True,target_c=28)],enabled=True,eco=True)
sample(28)
assert s.speed==2 and s.usage.starts==1
sample(28)
assert s.usage.runtime>=29

# Fast response observed in the 28 C installation. The guard must still win.
reset()
for i,t in enumerate((29.12,28.84,28.30,27.82,27.50,27.27,27.05,26.80,26.64,26.59,26.50)):
    tick(t,28)
    if i<10:
        assert s.on
assert not s.on
for t in (26.95,27.46,27.85,28.12,28.32,28.47):
    tick(t,28)
assert s.cycles==1 and s.rate>12 and s.coast==0
assert forecast([29,28.8,28.6,28.4,28.2],-1,.2,0)['minutes']==.5
