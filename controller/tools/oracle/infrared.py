"""Stub for the oracle: the generator replaces transmit()."""
def ready(d):
    pass

def transmit(cmd, d=None):
    raise AssertionError('generator must replace transmit')
