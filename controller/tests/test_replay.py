"""Accelerated two-day run. No disk writes or real IR."""
import control
import infrared

clock=0
last=-10
starts=0
last_power=-1000
def wait(seconds):
    global clock
    clock+=seconds

def transmit(cmd,d=None):
    global last,starts,last_power
    assert clock-last>=.5
    last=clock
    if cmd['role'].startswith('power'):
        assert clock-last_power>=300
        last_power=clock
    if cmd['role']=='power_on':
        starts+=1

control.uptime=lambda: clock
control.sleep=wait
infrared.transmit=transmit
room=dict(id=1,enabled=True,target_c=25)
device=dict(id=1,room_id=1,name='AC',thermal_effect='cools',enabled=True,
            commands=[dict(role=role,label=role,level=0) for role in ('power_on','power_off')])
data=dict(rooms=[room],devices=[device],enabled=True,comfort=True,adaptive=True,
          eco=True,coordinate=True)
c=control.Controller(lambda msg: None)
s=c.state(device)
temp=26
for i in range(5761):
    clock+=30
    temp+=(-.06 if s.on else .025)
    valid=not 500<=i<505
    if i==1200:
        room['enabled']=False
    if i==1204:
        room['enabled']=True
    if i==2000:
        room['target_c']=25.5
    before=last
    c.sample(data,dict(valid=valid,temp_c=temp,humidity_pct=67),clock)
    if not valid or not room['enabled']:
        assert last==before
    assert len(c.history)<=31 and len(s.trend)<=31 and len(s.tail)<=6
assert starts>30 and s.cycles>20 and s.usage.previous['observed_s']==86400
assert len(c.history)==31 and not s.fault
print('48 h simulated. Starts, learned cycles, prior day:',starts,s.cycles,s.usage.previous)
