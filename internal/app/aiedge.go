package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Under full access the composer's edge is red with light running along
// it, a standing warning that nothing the agent does is asked about.
const (
	edgeWidth  = 2
	edgeTurn   = 6 * time.Second // once around the box
	edgeRate   = 30              // frames a second
	edgeLights = 2
	// edgeSteps is how many pieces the edge's gradient has: a gradient
	// takes 32 stops at most.
	edgeSteps = 30
	edgeDim   = 0.3 // the edge's strength between the lights
)

// drawFullEdge draws the edge of a box r with corners of radius rad. Where
// the desktop asks for less motion (still) it is plain red. Only the edge
// is painted again as the light runs, without building the view.
func drawFullEdge(p *ui.Painter, r ui.Rect, rad float32, col style.Color, still bool) {
	// The stroke's middle, for it to stay inside the box.
	const in = edgeWidth / 2
	r = ui.Rect{X: r.X + in, Y: r.Y + in, W: r.W - 2*in, H: r.H - 2*in}
	rad = min(rad-in, r.W/2, r.H/2)
	if rad <= 0 {
		return
	}
	path := edgePath(r, rad)
	if still {
		p.StrokePath(path, edgeWidth, col)
		return
	}
	turn := float32(p.Now().UnixMilli()%edgeTurn.Milliseconds()) / float32(edgeTurn.Milliseconds())
	p.StrokePathConicGradient(path, edgeWidth, edgeGradient(r, rad, col, turn))
	p.AnimationFrameRate(edgeRate)
}

// edgePath is the outline of r with corners of radius rad.
func edgePath(r ui.Rect, rad float32) *ui.Path {
	const k = 0.5523 // a quarter circle as a cubic curve
	x0, y0, x1, y1, h := r.X, r.Y, r.X+r.W, r.Y+r.H, rad*(1-k)
	path := &ui.Path{}
	return path.MoveTo(x0+rad, y0).
		LineTo(x1-rad, y0).CubeTo(x1-h, y0, x1, y0+h, x1, y0+rad).
		LineTo(x1, y1-rad).CubeTo(x1, y1-h, x1-h, y1, x1-rad, y1).
		LineTo(x0+rad, y1).CubeTo(x0+h, y1, x0, y1-h, x0, y1-rad).
		LineTo(x0, y0+rad).CubeTo(x0, y0+h, x0+h, y0, x0+rad, y0).
		Close()
}

// edgeGradient lights the edge as it is turn of the way around, each light
// a bright head with a tail fading behind it. The gradient's stops sit at
// even distances along the edge, not at even angles, so that a light runs
// as fast along a long side as along a short one.
func edgeGradient(r ui.Rect, rad float32, col style.Color, turn float32) ui.ConicGradient {
	round := 2*(r.W+r.H) - 8*rad + 2*math.Pi*rad
	angle := func(i int) float64 {
		at := float32(math.Mod(float64(turn)+float64(i)/edgeSteps, 1)) * round
		x, y := edgeAt(r, rad, at)
		return math.Atan2(float64(x-r.X-r.W/2), float64(r.Y+r.H/2-y)) * 180 / math.Pi
	}
	from := angle(0)
	stops := make([]ui.GradientStop, edgeSteps+1)
	for i := range stops {
		at := math.Mod(angle(i)-from+360, 360) / 360
		if i == edgeSteps {
			at = 1
		}
		_, tail := math.Modf(float64(i*edgeLights) / edgeSteps)
		stops[i] = ui.GradientStop{Color: col.Alpha(float32(edgeDim + (1-edgeDim)*tail*tail)), At: float32(at)}
	}
	return ui.ConicGradient{Stops: stops, Angle: float32(from)}
}

// edgeAt is the point at a distance clockwise along the edge of r, from the
// start of its top side.
func edgeAt(r ui.Rect, rad, at float32) (x, y float32) {
	w, h, arc := r.W-2*rad, r.H-2*rad, rad*math.Pi/2
	// Each side runs from its start in its direction, then its corner
	// turns around its center.
	for _, s := range []struct{ x, y, dx, dy, long float32 }{
		{r.X + rad, r.Y, 1, 0, w},
		{r.X + r.W, r.Y + rad, 0, 1, h},
		{r.X + r.W - rad, r.Y + r.H, -1, 0, w},
		{r.X, r.Y + r.H - rad, 0, -1, h},
	} {
		if at <= s.long {
			return s.x + s.dx*at, s.y + s.dy*at
		}
		if at -= s.long; at <= arc {
			sin, cos := math.Sincos(float64(at / rad))
			fwd, side := float32(sin)*rad, float32(1-cos)*rad
			return s.x + s.dx*(s.long+fwd) - s.dy*side, s.y + s.dy*(s.long+fwd) + s.dx*side
		}
		at -= arc
	}
	return r.X + rad, r.Y
}
