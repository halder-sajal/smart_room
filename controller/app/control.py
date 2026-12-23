"""30 s controller. All durations use Linux uptime, independent of NTP."""
from time import sleep
import infrared
import learning
from forecast import forecast
from usage import Usage

def uptime():
    with open('/proc/uptime') as f:
        return float(f.read().split()[0])

def comfort(target,h,enabled):
    # Discrete steps avoid continually changing the target during learning.
    if not enabled or h is None or not 0<=h<=100:
        return target
    offset=-.5 if h>=75 else -.25 if h>=65 else .25 if h<35 else 0
    return min(32,max(10,target+offset))

def tier(t,h):
    n=sum([t>=x for x in (24,26,28)])
    return n+1 if 0<n<3 and h>=70 else n

def delta(a,n):
    return (sum(a[-3:])-sum(a[-3-n:len(a)-n]))/3

def sustained(a,d):
    return len(a)>=11 and d*delta(a,8)>=.15 and all(
        d*(a[i]-a[i-8])>=.1 for i in (-3,-2,-1))

class State:
    def __init__(self,effect):
        self.effect=effect
        self.last=-1000
        self.usage=Usage()
        self.reason=''
        self.label=''
        learning.reset(self)
        self.power(False,None,0)
        self.known=False

    def clear(self):
        self.trend=[]
        self.tail=[]
        self.learn=False
        self.check=False
        self.rest_start=None
        self.forecast=None
        self.reason=''
        self.eta=0
        self.status='UNVERIFIED' if self.on else 'OFF'

    def power(self,on,t,now):
        if self.usage.start is not None:
            self.usage.record(now,self.on and self.known)
        self.fault=''
        self.known=True
        self.on=on
        self.since=now
        self.start=t if on else None
        self.off=None
        self.early=False
        self.speed=self.retry=self.off_retry=0
        self.speed_since=now
        self.clear()

    def view(self,d,now):
        return dict(device_id=d['id'],name=d['name'],room_id=d['room_id'],
            reason=self.fault or self.reason,ir_error=bool(self.fault),enabled=d['enabled'],thermal_effect=self.effect,tracked=self.known,
            usage=self.usage.totals(),previous_usage=self.usage.previous,
            forecast=self.forecast,mean_on_s=int(self.run_s),mean_off_s=int(self.rest_s),
            rebound_c_h=self.rebound,restart_c=self.restart_band(),assumed_on=self.on,duration_s=int(now-self.since),verification=self.status,
            guard_s=max(0,int(300-now+self.last)),start_c=self.start,off_temp_c=self.off,
            speed=self.speed,speed_duration_s=int(now-self.speed_since),last_command=self.label,
            off_check_s=max(0,int(600-now+self.last)) if self.check else 0,
            retries=self.retry,off_retries=self.off_retry,cycles=self.cycles,
            coast_c=self.coast,typical_c_h=self.rate,eta_min=round(self.eta),
            early_stop=self.early,observing=bool(self.tail),
            delta_c=delta(self.trend,len(self.trend)-3) if len(self.trend)>=6 else None,
            rate_c_h=self.slope())

    adaptive=False
    eco=False

    def restart_band(self):
        if not self.adaptive or self.cycles<2 or not self.rest_s:
            return .75
        # Anticipate up to one tick of fast rebound, never widen the band.
        # For short cycles, Eco defers that optional pre-start to the normal limit.
        if self.eco and (self.run_s<600 or self.rest_s<600):
            return .75
        return .75-min(.1,self.rebound/120)

    def slope(self):
        n=len(self.trend)-3
        return delta(self.trend,n)*120/n if n>=3 else 0

    def watch_off(self,t,target):
        self.check=True
        self.target=target
        self.off=t
        self.prior=tuple(getattr(self,k) for k in learning.FIELDS)
        self.trend=[t]
        self.status='OFF_SETTLING'

class Controller:
    def __init__(self,log):
        self.states={}
        self.log=log
        self.history=[]
        self.last=0
        self.candidate=None
        self.tx=-1
        self.targets={}

    def state(self,d):
        i=d['id']
        if i not in self.states:
            self.states[i]=State(d['thermal_effect'])
        s=self.states[i]
        if s.effect!=d['thermal_effect']:
            s.effect=d['thermal_effect']
            s.clear()
            learning.reset(s)
            s.speed=0
        return s

    def send(self,d,cmd):
        wait=self.tx+.5-uptime()
        if wait>0:
            sleep(wait)
        s=self.state(d)
        # Nothing has been sent if the board is missing or offline.
        infrared.ready(d)
        try:
            infrared.transmit(cmd,d)
        except (OSError,ValueError) as exc:
            # Delivery is ambiguous after a lost ACK. Especially for toggles,
            # do not send another automatic command until a human resolves it.
            s.clear()
            s.last=uptime()
            s.known=False
            s.fault='IR transfer failed · check power and correct estimate'
            self.log(d['name']+' · '+s.fault)
            raise ValueError(s.fault+' ('+str(exc)+')')
        finally:
            self.tx=uptime()
        s.label=cmd['label']
        if not s.on and (cmd['role']=='power_on' or (cmd['role']=='power' and s.known)):
            s.usage.record(self.tx,False,start=True)
        self.log(d['name']+' · '+cmd['label'])

    def manual(self,d,r,cmd,t,enabled):
        self.send(d,cmd)
        s=self.state(d)
        role=cmd['role']
        s.clear()
        if role=='speed':
            s.speed=cmd['level']
            s.speed_since=self.tx
        if role in ('power','power_on','power_off'):
            uncertain=role=='power' and not s.known
            s.power(not s.on if role=='power' else role=='power_on',t,self.tx)
            if uncertain:
                s.known=False
                s.on=False
                s.fault='Toggle sent · confirm actual power state'
            s.last=self.tx
            if enabled and s.known and not s.on and s.effect=='cools' and t is not None:
                s.watch_off(t,r['target_c'])

    def fire(self,d,role,level=0,toggle=False):
        s=self.state(d)
        options=[role]
        if toggle and s.known:
            options.append('power')
        for option in options:
            for cmd in d['commands']:
                if cmd['role']==option and cmd['level']==level:
                    self.send(d,cmd)
                    return
        raise ValueError('Missing '+role+' or unknown toggle state')

    def sample(self,data,reading,now):
        gap=now-self.last>45
        self.last=now
        t=reading.get('temp_c') if reading['valid'] else None
        if gap or t is None:
            self.history=[]
            self.candidate=None
        if t is not None and self.history and abs(t-self.history[-1])>.8 and (
                self.candidate is None or abs(t-self.candidate)>.3):
            self.candidate=t
            t=None
        elif t is not None:
            if self.candidate is not None:
                self.history=[]
            self.candidate=None
            self.history=(self.history+[t])[-31:]
        h=reading.get('humidity_pct') if t is not None else None
        self.targets={str(r['id']):comfort(r['target_c'],h,data.get('comfort',False))
                      for r in data['rooms']}
        if h is None or not 0<=h<=100:
            h=50
        devices=data['devices']
        for device in devices:
            self.state(device)
        coordinate=data.get('coordinate',False)
        conflict=False
        if coordinate and t is not None:
            # All rooms share a single physical sensor. Avoid opposing starts.
            demands=set()
            for device in devices:
                state=self.state(device)
                if state.effect not in ('heats','cools'):
                    continue
                room=next(x for x in data['rooms'] if x['id']==device['room_id'])
                diff=t-self.targets[str(room['id'])]
                wanted=diff if state.effect=='cools' else -diff
                if state.on or (device['enabled'] and room['enabled'] and wanted>.75):
                    demands.add(state.effect)
            conflict=len(demands)>1
            devices=sorted(devices,key=lambda d:d['thermal_effect']=='circulates')
        for d in devices:
            s=self.state(d)
            s.reason=''
            r=next(x for x in data['rooms'] if x['id']==d['room_id'])
            s.adaptive=data.get('adaptive',False)
            s.eco=data.get('eco',False)
            outside=None if t is None else abs(t-r['target_c'])>.75
            s.usage.record(now,s.on and s.known,outside)
            active=data['enabled'] and d['enabled'] and r['enabled'] and s.effect!='none'
            if gap or not active or t is None:
                s.clear()
            if not active or t is None:
                continue
            if s.fault:
                s.status='WARNING'
                continue
            old=s.status
            try:
                if s.effect=='circulates':
                    assist=0
                    if coordinate and not conflict:
                        target=self.targets[str(r['id'])]
                        for unit in devices:
                            ac=self.state(unit)
                            if (unit['room_id']!=d['room_id'] or not unit['enabled']
                                    or ac.effect!='cools' or not ac.known):
                                continue
                            if ac.on and target<t<=target+1:
                                assist=max(assist,2)
                            elif not ac.on and ac.off is not None and now-ac.since<300 and t>=target-.25:
                                assist=max(assist,1)
                    if s.eco and t<=self.targets[str(r['id'])]+.25 and h<70 and not assist:
                        assist=-1
                    self.fan(d,s,t,h,now,assist)
                elif conflict and not s.on:
                    s.clear()
                    s.reason='Heating and cooling demands conflict'
                else:
                    self.primary(d,s,t,self.targets[str(r['id'])],now)
            except (OSError,ValueError) as e:
                s.clear()
                s.status='WARNING'
                if not s.fault:
                    s.reason=str(e)
                if old!=s.status:
                    self.log(d['name']+' · '+str(e))
            if old!=s.status:
                self.log('Device %d: %s'%(d['id'],s.status))

    def fan(self,d,s,t,h,now,assist=0):
        n=tier(t,h)
        if s.on and n<s.speed:
            n=min(s.speed,tier(t+.2,h+2))
        if assist<0:
            if n>1:
                n-=1
                s.reason='Eco · lower fan tier near target'
        elif assist:
            n=max(n,assist)
            s.reason='Assisting cooling' if assist==2 else 'Circulating after cooling'
        if n:
            levels=[cmd['level'] for cmd in d['commands'] if cmd['role']=='speed']
            if levels:
                n=min(levels,key=lambda level:(abs(level-n),level))
            else:
                s.reason='Power only · no fan speeds assigned'
        if n and not s.on and not any(cmd['role'] in ('power_off','power') for cmd in d['commands']):
            raise ValueError('Learn and tag an OFF command')
        if bool(n)!=s.on:
            if now-s.last<300:
                return
            self.fire(d,'power_on' if n else 'power_off',toggle=True)
            s.power(bool(n),t,self.tx)
            s.last=self.tx
        if n and levels and n!=s.speed:
            self.fire(d,'speed',n)
            s.speed=n
            s.speed_since=self.tx
            s.status='UNVERIFIED'

    def primary(self,d,s,t,target,now):
        direction=-1 if s.effect=='cools' else 1
        error=direction*(target-t)
        alone=True
        for other in self.states.values():
            if other is s or other.effect=='circulates':
                continue
            if other.on:
                alone=False
            if s.on:
                other.learn=other.check=False
                other.tail=[]
                other.rest_start=None
        if not alone or getattr(s,'target',target)!=target:
            s.rest_start=None
            s.forecast=None
            s.tail=[]
            s.learn=False
            if s.check:
                s.clear()
        if s.tail:
            s.tail.append(t)
            if len(s.tail)==7:
                coast=direction*(sum(s.tail[-3:])/3-s.tail[0])
                if -.6<=coast<=.6 or (coast<-.6 and all(direction*(v-s.tail[0])<0 for v in s.tail[1:])):
                    w=.35 if s.cycles else 1
                    s.rate+=w*(s.cycle_rate-s.rate)
                    s.coast+=w*(min(.25,max(0,coast))-s.coast)
                    if direction*(t-target)<-.05:
                        s.coast*=.5
                    s.run_s+=w*(min(86400,s.cycle_s)-s.run_s)
                    s.rest_start=t
                    s.cycles+=1
                    self.log(d['name']+' · learned cycle %d'%s.cycles)
                s.tail=[]
        if not s.on:
            if error<=s.restart_band():
                if s.check:
                    self.verify_off(d,s,t,now)
                return
            if s.check:
                s.check=False
                s.status='OFF'
                s.trend=[]
            if now-s.last<300:
                return
            # An automatic start must have a way to stop.
            if not any(c['role'] in ('power','power_off') for c in d['commands']):
                raise ValueError('Learn and tag an OFF command')
            self.fire(d,'power_on',toggle=True)
            if s.rest_start is not None and 300<=now-s.since<=86400:
                elapsed=now-s.since
                rebound=direction*(s.rest_start-t)*3600/(elapsed-180)
                w=.35 if s.rest_s else 1
                s.rest_s+=w*(elapsed-s.rest_s)
                s.rebound+=w*(min(60,max(0,rebound))-s.rebound)
            s.power(True,t,self.tx)
            s.last=self.tx
            s.learn=alone
            s.target=target
            for other in self.states.values():
                if other is not s:
                    other.learn=other.check=False
                    other.tail=[]
                    other.rest_start=None
        previous=s.forecast
        s.forecast=None
        if error>0:
            if not alone:
                s.trend=[]
                s.eta=0
                s.status='UNVERIFIED'
                s.reason='Multiple units active · response is ambiguous'
                return
            rate=self.verify(d,s,t,direction,error)
            if alone and s.learn and s.status in ('STARTING','WORKING'):
                s.forecast=forecast(s.trend,direction,error,s.coast if s.cycles>=2 else 0)
                if s.forecast and (not previous or previous['stop']!=s.forecast['stop']):
                    action='stop' if s.forecast['stop'] else 'continue'
                    self.log(d['name']+' · forecast would '+action)
            if s.adaptive and s.forecast:
                rate=s.forecast['rate']
            # Use the full learned residual only if both estimates agree
            # and the projected movement stays within one minute.
            margin=min(s.coast-.05,rate/30)
            if s.eco and s.adaptive and s.forecast and s.forecast['minutes']<=1:
                margin=max(margin,min(s.coast,rate/60))
            if not (s.learn and s.cycles>=2 and s.coast>=.1 and
                    s.status=='WORKING' and error<=margin):
                return
        if now-s.last<300:
            s.eta=0
            if error<=0:
                # A fast unit can cross target before its minimum run ends.
                # Keep observing while the guard delays the OFF command.
                s.trend=(s.trend+[t])[-31:]
                s.status='AT_TARGET'
            return
        hours=(now-s.since)/3600
        progress=direction*(t-s.start) if s.start is not None else 0
        learn=s.learn and hours>=5/60 and .3<=progress<=60*hours and direction*s.slope()>0
        self.fire(d,'power_off',toggle=True)
        s.power(False,t,self.tx)
        s.last=self.tx
        s.early=error>0
        if s.early:
            self.log(d['name']+' · stopped early for learned residual movement')
        if direction<0 and alone:
            s.watch_off(t,target)
        if learn:
            s.cycle_s=hours*3600
            s.cycle_rate=progress/hours
            s.tail=[t]

    def verify(self,d,s,t,direction,error):
        a=s.trend=(s.trend+[t])[-31:]
        n=len(a)
        if n<11:
            s.status='RETRYING' if s.retry else 'STARTING'
            return 0
        progress=direction*delta(a,n-3)
        recent=direction*delta(a,8)
        rate=direction*s.slope()
        rate=(rate+recent*15)/2 if min(rate,recent*15)>=.75 else 0
        if rate and s.cycles>=2:
            rate=.75*rate+.25*s.rate
        s.eta=60*error/rate if rate else 0
        threshold=.3 if s.cycles<2 else min(.3,max(.15,s.rate*7/60))
        if n==31 and progress+.00001<threshold:
            if error<=.5 or recent>=.15:
                s.status='MONITORING'
            elif s.retry or s.status=='WARNING' or not any(
                    cmd['role']=='power_on' for cmd in d['commands']):
                s.status='WARNING'
            else:
                s.retry=1
                self.fire(d,'power_on')
                s.learn=False
                s.last=self.tx
                s.trend=[]
                s.eta=0
                s.status='RETRYING'
        elif sustained(a,-direction):
            s.status='OPPOSITE'
        elif progress+.00001>=threshold:
            s.status='WORKING'
        elif n>=21 and progress<threshold*2/3:
            s.status='SUSPECT'
        else:
            s.status='IMPROVING' if progress>=.1 else 'NO_RESPONSE'
        if s.status in ('WARNING','SUSPECT','NO_RESPONSE','OPPOSITE'):
            s.reason='Weak response · check appliance' if s.status!='OPPOSITE' else 'Temperature moving away from target'
        return rate

    def verify_off(self,d,s,t,now):
        a=s.trend=(s.trend+[t])[-31:]
        if now-s.last<600 or len(a)<21:
            if not s.off_retry and now-s.last>=300:
                s.status='OFF_CHECKING'
            return
        # The prior coast may be revised by the current verification.
        residual=s.prior[2] if s.prior[0]>=2 else .25
        limit=min(s.target-.3,s.off-residual-.1)
        s.check=False
        s.status='OFF'
        if sustained(a,-1) and max(a[-3:])<=limit and delta(a,4)<=-.05:
            for key,value in zip(learning.FIELDS,s.prior):
                setattr(s,key,value)
            s.rest_start=None
            if s.off_retry or not any(c['role']=='power_off' for c in d['commands']):
                s.status='OFF_WARNING'
                return
            self.fire(d,'power_off')
            s.off_retry=1
            s.check=True
            s.last=self.tx
            s.trend=[t]
            s.status='OFF_RETRYING'
