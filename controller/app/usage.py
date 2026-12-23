"""Two bounded, consecutive 24 h windows measured from first observation."""
DAY=86400

class Usage:
    def __init__(self):
        self.start=None
        self.previous=None
        self.reset()

    def reset(self):
        self.runtime=self.starts=self.outside=self.observed=0

    def totals(self):
        return dict(runtime_s=int(self.runtime),starts=self.starts,
                    outside_s=int(self.outside),observed_s=int(self.observed))

    def record(self,now,on,outside=None,start=False):
        if self.start is None:
            self.start=self.last=now
        if now<self.last:
            return
        if now-self.last>45:
            outside=None
        if now-self.start>=DAY:
            end=self.start+DAY
            if on:
                self.runtime+=end-self.last
            if outside is not None:
                self.observed+=end-self.last
                if outside:
                    self.outside+=end-self.last
            self.previous=self.totals() if now-end<DAY else None
            self.start+=int((now-self.start)//DAY)*DAY
            self.last=self.start
            self.reset()
        dt=now-self.last
        if on:
            self.runtime+=dt
        if start:
            self.starts+=1
        if outside is not None and dt<=45:
            self.observed+=dt
            if outside:
                self.outside+=dt
        self.last=now
