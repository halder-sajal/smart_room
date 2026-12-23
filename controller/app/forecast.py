"""Fit up to five minutes of uninterrupted 30-second measurements."""
def forecast(values, direction, error, coast):
    if len(values)<5 or error<=0:
        return None
    a=values[-11:]
    n=len(a)
    centre=(n-1)/2
    mean=sum(a)/n
    xx=n*(n*n-1)/12
    change=sum((i-centre)*(a[i]-mean) for i in range(n))/xx
    # A short window is useful only when rapid change dominates noise.
    if change*direction<(.1 if n<11 else .75/120) or abs(change)>.5:
        return None
    residual=sum((a[i]-mean-(i-centre)*change)**2 for i in range(n))
    explained=xx*change*change
    if residual>explained*.25 or abs(a[-1]-mean-centre*change)>.12:
        return None
    eta=error/(2*abs(change))
    return dict(minutes=round(eta,1),rate=round(abs(change)*120,2),
                stop=n==11 and coast>=.1 and error<=min(coast-.05,4*abs(change)))
