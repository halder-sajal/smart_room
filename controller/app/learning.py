"""Persist bounded summaries only. Never reload an actuator state or a timer."""
import os
import json

FIELDS=('cycles','rate','coast','run_s','rest_s','rebound')
LIMITS=(1000000,60.01,.25,86400,86400,60)

def reset(s):
    for name in FIELDS:
        setattr(s,name,0)

def identity(d):
    return '%d/%s/%d'%(d['id'],d['thermal_effect'],d.get('generation',0))

def load(data,control):
    try:
        with open('learning.json') as f:
            payload=json.loads(f.read(8193))
        if payload['version']!=1:
            raise ValueError()
        rows=payload['rows']
        if not isinstance(rows,dict):
            raise ValueError()
        for d in data['devices']:
            row=rows.get(identity(d))
            if not isinstance(row,list) or len(row)!=len(FIELDS):
                continue
            if type(row[0]) is not int or not all(
                    type(v) in (int,float) and 0<=v<=limit for v,limit in zip(row,LIMITS)):
                continue
            s=control.state(d)
            for k,v in zip(FIELDS,row):
                setattr(s,k,v)
    except (OSError,KeyError,TypeError,ValueError,OverflowError):
        if 'learning.json' in os.listdir('.'):
            control.log('Learning unavailable · using defaults')

class Store:
    def __init__(self,data,control):
        self.control=control
        self.next_write=0
        self.previous={}
        load(data,control)
        self.previous=self.snapshot(data)

    def snapshot(self,data):
        rows={}
        for d in data['devices']:
            s=self.control.state(d)
            key=identity(d)
            # Do not commit provisional cooling cycles before OFF verification.
            if s.check and key in self.previous:
                rows[key]=self.previous[key]
            elif not s.check and s.cycles:
                rows[key]=[getattr(s,k) for k in FIELDS]
        return rows

    def update(self,data,now,force=False):
        if not force and now<self.next_write:
            return
        rows=self.snapshot(data)
        if rows==self.previous:
            return
        self.next_write=now+1800
        try:
            text=json.dumps(dict(version=1,rows=rows))
            with open('learning.tmp','w') as f:
                if f.write(text)!=len(text):
                    raise OSError('Short write')
            os.rename('learning.tmp','learning.json')
            self.previous=rows
        except OSError:
            self.control.log('Could not save learning · retry in 30 min')
