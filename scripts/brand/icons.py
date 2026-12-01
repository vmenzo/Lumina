# Generates the Lumina icon SVGs (icon / maskable / apple) into the directory given as argv[1].
import math, sys
out = sys.argv[1]
def blades(cx, cy, R, r, rot=-90):
    pts=[(cx+r*math.cos(math.radians(rot+60*i)), cy+r*math.sin(math.radians(rot+60*i))) for i in range(6)]
    segs=[]
    for i in range(6):
        x0,y0=pts[i]; x1,y1=pts[(i+1)%6]
        dx,dy=x1-x0,y1-y0; L=math.hypot(dx,dy); dx/=L; dy/=L
        fx,fy=x0-cx,y0-cy; b=fx*dx+fy*dy; c=fx*fx+fy*fy-R*R
        t=-b+math.sqrt(b*b-c)
        segs.append(f"M{x0:.2f} {y0:.2f}L{x0+dx*t:.2f} {y0+dy*t:.2f}")
    return " ".join(segs)
DEFS='''<defs><linearGradient id="bg" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#6366F1"/><stop offset="0.55" stop-color="#8B5CF6"/><stop offset="1" stop-color="#D946EF"/></linearGradient><radialGradient id="glow" cx="0.3" cy="0.22" r="0.8"><stop offset="0" stop-color="#fff" stop-opacity="0.35"/><stop offset="0.6" stop-color="#fff" stop-opacity="0"/></radialGradient><radialGradient id="core" cx="0.5" cy="0.5" r="0.5"><stop offset="0" stop-color="#FFF7D6"/><stop offset="0.55" stop-color="#FDE68A"/><stop offset="1" stop-color="#FDE68A" stop-opacity="0"/></radialGradient></defs>'''
def icon(rounded=True, scale=1.0):
    rx=' rx="116"' if rounded else ''
    R,r,sw,cr=150*scale,58*scale,26*scale,46*scale
    return ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">'+DEFS+
      f'<rect width="512" height="512"{rx} fill="url(#bg)"/><rect width="512" height="512"{rx} fill="url(#glow)"/>'
      f'<circle cx="256" cy="256" r="{cr:.1f}" fill="url(#core)"/>'
      f'<circle cx="256" cy="256" r="{R:.1f}" fill="none" stroke="#fff" stroke-width="{sw:.1f}"/>'
      f'<path d="{blades(256,256,R,r)}" fill="none" stroke="#fff" stroke-width="{sw:.1f}" stroke-linecap="round"/></svg>\n')
open(f'{out}/icon.svg','w').write(icon())
open(f'{out}/maskable.svg','w').write(icon(False,0.74))
open(f'{out}/apple.svg','w').write(icon(False,0.92))
