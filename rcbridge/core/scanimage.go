// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"image"
	"math"
	"runtime"
	"slices"
	"sync"

	"golang.org/x/image/draw"
)

// Finding a sheet of paper in a photo and turning it into a page.

type point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// The corners of a page, clockwise from the top left. They are relative to the
// size of the photo.
type corners [4]point

const (
	// Finding the page works better without the details.
	detectSize = 360
	refineSize = 1200
	// The size of A4 with about 250 dpi.
	maxPageSize = 3000
	a4Ratio     = 297.0 / 210
)

var defaultCorners = corners{{0.04, 0.04}, {0.96, 0.04}, {0.96, 0.96}, {0.04, 0.96}}

// Every row is independent.
func parallelRows(height int, block func(y int)) {
	var group sync.WaitGroup
	workers := max(1, min(8, runtime.GOMAXPROCS(0)))
	for i := range workers {
		group.Go(func() {
			for y := i * height / workers; y < (i+1)*height/workers; y++ {
				block(y)
			}
		})
	}
	group.Wait()
}

func scaledTo(source *image.RGBA, size int) *image.RGBA {
	w, h := source.Rect.Dx(), source.Rect.Dy()
	scale := min(1, float64(size)/float64(max(w, h)))
	target := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))))
	draw.BiLinear.Scale(target, target.Rect, source, source.Rect, draw.Src, nil)
	return target
}

// The average of the pixels around every pixel, for ignoring noise.
func blurred(source *image.RGBA) *image.RGBA {
	w, h := source.Rect.Dx(), source.Rect.Dy()
	target := image.NewRGBA(source.Rect)
	parallelRows(h, func(y int) {
		for x := range w {
			var sum [3]int
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					i := source.PixOffset(min(w-1, max(0, x+dx)), min(h-1, max(0, y+dy)))
					for c := range sum {
						sum[c] += int(source.Pix[i+c])
					}
				}
			}
			i := target.PixOffset(x, y)
			for c := range sum {
				target.Pix[i+c] = uint8(sum[c] / 9)
			}
			target.Pix[i+3] = 255
		}
	})
	return target
}

// How the brightness changes. A sheet may have the same brightness as the table,
// but not the same color, so this uses the color that changes the most.
type gradient struct {
	w, h   int
	dx, dy []float32
	size   []float32
}

func newGradient(source *image.RGBA) *gradient {
	w, h := source.Rect.Dx(), source.Rect.Dy()
	g := &gradient{w, h, make([]float32, w*h), make([]float32, w*h), make([]float32, w*h)}
	parallelRows(h, func(y int) {
		if y == 0 || y == h-1 {
			return
		}
		for x := 1; x < w-1; x++ {
			i := source.PixOffset(x, y)
			for c := range 3 {
				at := func(dx, dy int) float32 { return float32(source.Pix[i+c+4*dx+source.Stride*dy]) }
				dx := (at(1, -1) + 2*at(1, 0) + at(1, 1) - at(-1, -1) - 2*at(-1, 0) - at(-1, 1)) / 4
				dy := (at(-1, 1) + 2*at(0, 1) + at(1, 1) - at(-1, -1) - 2*at(0, -1) - at(1, -1)) / 4
				if size := float32(math.Hypot(float64(dx), float64(dy))); size > g.size[y*w+x] {
					g.dx[y*w+x], g.dy[y*w+x], g.size[y*w+x] = dx, dy, size
				}
			}
		}
	})
	return g
}

// x*cos + y*sin = rho
type line struct {
	cos, sin, rho float64
	// The edge of the photo. The page may be larger than the photo.
	border bool
}

func (l line) cross(o line) (point, bool) {
	d := l.cos*o.sin - o.cos*l.sin
	if math.Abs(d) < 1e-6 {
		return point{}, false
	}
	return point{(l.rho*o.sin - o.rho*l.sin) / d, (l.cos*o.rho - o.cos*l.rho) / d}, true
}

const maxLines = 11

// Find the longest straight edges (Hough transform). The first ones are more or
// less horizontal, the second ones vertical.
func (g *gradient) lines(strong float32) (horizontal []line, vertical []line) {
	const angles = 180
	diagonal := int(math.Hypot(float64(g.w), float64(g.h))) + 2
	width := 2*diagonal + 1
	votes := make([]float32, angles*width)
	var cos, sin [angles]float64
	for a := range angles {
		sin[a], cos[a] = math.Sincos(float64(a) * math.Pi / angles)
	}

	for y := 1; y < g.h-1; y++ {
		for x := 1; x < g.w-1; x++ {
			i := y*g.w + x
			size := g.size[i]
			if size < strong/3 {
				continue
			}
			angle := math.Atan2(float64(g.dy[i]), float64(g.dx[i]))
			// Only keep the middle of an edge.
			sx, sy := int(math.Round(math.Cos(angle))), int(math.Round(math.Sin(angle)))
			if g.size[i+sy*g.w+sx] > size || g.size[i-sy*g.w-sx] >= size {
				continue
			}
			center := int(math.Round(angle*angles/math.Pi)) + angles
			for d := -3; d <= 3; d++ {
				a := (center + d + angles) % angles
				rho := int(math.Round(float64(x)*cos[a]+float64(y)*sin[a])) + diagonal
				votes[a*width+rho] += min(size, strong)
			}
		}
	}

	type peak struct {
		a, rho int
		votes  float32
	}
	var peaks []peak
	for a := range angles {
		for rho := 1; rho < width-1; rho++ {
			v := votes[a*width+rho] + (votes[a*width+rho-1]+votes[a*width+rho+1])/2
			if v > strong*float32(min(g.w, g.h))/12 {
				peaks = append(peaks, peak{a, rho, v})
			}
		}
	}
	slices.SortFunc(peaks, func(a, b peak) int {
		if a.votes > b.votes {
			return -1
		} else if a.votes < b.votes {
			return 1
		}
		return (a.a-b.a)*width + a.rho - b.rho
	})

	var found []line
	cx, cy := float64(g.w)/2, float64(g.h)/2
	for _, p := range peaks {
		l := line{cos: cos[p.a], sin: sin[p.a], rho: float64(p.rho - diagonal)}
		isVertical := math.Abs(l.cos) > math.Abs(l.sin)
		if isVertical && len(vertical) >= maxLines || !isVertical && len(horizontal) >= maxLines {
			continue
		}
		known := slices.ContainsFunc(found, func(o line) bool {
			dot := l.cos*o.cos + l.sin*o.sin
			// The distance in the middle of the photo is what matters.
			distance := math.Abs((cx*l.cos + cy*l.sin - l.rho) - math.Copysign(1, dot)*(cx*o.cos+cy*o.sin-o.rho))
			return math.Abs(dot) > 0.99 && distance < 5
		})
		if known {
			continue
		}
		found = append(found, l)
		if isVertical {
			vertical = append(vertical, l)
		} else {
			horizontal = append(horizontal, l)
		}
	}
	horizontal = append(horizontal, line{0, 1, 1, true}, line{0, 1, float64(g.h - 2), true})
	vertical = append(vertical, line{1, 0, 1, true}, line{1, 0, float64(g.w - 2), true})
	return horizontal, vertical
}

type detector struct {
	image    *image.RGBA
	gradient *gradient
	strong   float64
}

func (d *detector) pixel(x, y float64) ([3]float64, bool) {
	ix, iy := int(math.Round(x)), int(math.Round(y))
	if ix < 0 || iy < 0 || ix >= d.gradient.w || iy >= d.gradient.h {
		return [3]float64{}, false
	}
	i := d.image.PixOffset(ix, iy)
	return [3]float64{float64(d.image.Pix[i]), float64(d.image.Pix[i+1]), float64(d.image.Pix[i+2])}, true
}

// How much of a side looks like the edge of a sheet: from 0 to 1. The inside is
// to the right when going from a to b.
func (d *detector) support(a, b point) float64 {
	length := math.Hypot(b.X-a.X, b.Y-a.Y)
	nx, ny := -(b.Y-a.Y)/length, (b.X-a.X)/length
	const samples = 36
	total := 0.0
	for i := range samples {
		t := 0.03 + 0.94*float64(i)/(samples-1)
		x, y := a.X+t*(b.X-a.X), a.Y+t*(b.Y-a.Y)

		edge := 0.0
		for offset := -2.0; offset <= 2; offset++ {
			ix, iy := int(math.Round(x+offset*nx)), int(math.Round(y+offset*ny))
			if ix > 0 && iy > 0 && ix < d.gradient.w-1 && iy < d.gradient.h-1 {
				j := iy*d.gradient.w + ix
				dot := math.Abs(float64(d.gradient.dx[j])*nx + float64(d.gradient.dy[j])*ny)
				edge = max(edge, min(1, dot/d.strong))
			}
		}

		// Lines on the paper have the same color on both sides.
		difference := 0.0
		in, ok := d.pixel(x+5*nx, y+5*ny)
		out, ok2 := d.pixel(x-5*nx, y-5*ny)
		if ok && ok2 {
			for c := range in {
				change := in[c] - out[c]
				if change < 0 {
					// Paper is normally brighter than the table.
					change *= -0.5
				}
				difference = max(difference, change)
			}
		}
		total += edge * (0.15 + 0.85*min(1, difference/(1.5*d.strong)))
	}
	return total / samples
}

func area(q corners) float64 {
	sum := 0.0
	for i, p := range q {
		next := q[(i+1)%4]
		sum += p.X*next.Y - next.X*p.Y
	}
	return sum / 2
}

// Whether this could be a sheet that was photographed from above.
func isPlausible(q corners, w, h float64) bool {
	if area(q) < 0.1*w*h {
		return false
	}
	for i, p := range q {
		if p.X < -0.02*w || p.Y < -0.02*h || p.X > 1.02*w || p.Y > 1.02*h {
			return false
		}
		previous, next := q[(i+3)%4], q[(i+1)%4]
		ax, ay, bx, by := next.X-p.X, next.Y-p.Y, previous.X-p.X, previous.Y-p.Y
		la, lb := math.Hypot(ax, ay), math.Hypot(bx, by)
		if la < 1 || lb < 1 || ax*by-ay*bx <= 0 || math.Abs(ax*bx+ay*by)/(la*lb) > 0.6 {
			return false
		}
	}
	side := func(i int) float64 { return math.Hypot(q[i].X-q[(i+1)%4].X, q[i].Y-q[(i+1)%4].Y) }
	ratio := func(a, b float64) float64 { return min(a, b) / max(a, b) }
	return ratio(side(0), side(2)) > 0.4 && ratio(side(1), side(3)) > 0.4
}

// Returns false if there is probably no sheet that can be found.
func detectPage(photo *image.RGBA) (corners, bool) {
	small := scaledTo(photo, detectSize)
	w, h := float64(small.Rect.Dx()), float64(small.Rect.Dy())
	if w < 40 || h < 40 {
		return defaultCorners, false
	}
	small = blurred(small)
	d := &detector{image: small, gradient: newGradient(small)}

	sizes := slices.Clone(d.gradient.size)
	slices.Sort(sizes)
	// Low contrast is still an edge if there is nothing else.
	d.strong = min(40, max(7, float64(sizes[len(sizes)*95/100])))
	horizontal, vertical := d.gradient.lines(float32(d.strong))
	slices.SortFunc(horizontal, func(a, b line) int { return compareFloat(yAt(a, w/2), yAt(b, w/2)) })
	slices.SortFunc(vertical, func(a, b line) int { return compareFloat(xAt(a, h/2), xAt(b, h/2)) })

	var best corners
	var bestScore float64
	for i, top := range horizontal {
		for _, bottom := range horizontal[i+1:] {
			for j, left := range vertical {
				for _, right := range vertical[j+1:] {
					var q corners
					ok := true
					for k, pair := range [4][2]line{{top, left}, {top, right}, {bottom, right}, {bottom, left}} {
						var crosses bool
						q[k], crosses = pair[0].cross(pair[1])
						ok = ok && crosses
					}
					if !ok || !isPlausible(q, w, h) {
						continue
					}

					total, lowest, borders := 0.0, 1.0, 0
					for k, side := range [4]line{top, right, bottom, left} {
						support := 0.3
						if side.border {
							borders++
						} else {
							support = d.support(q[k], q[(k+1)%4])
							lowest = min(lowest, support)
						}
						total += support / 4
					}
					if borders > 2 {
						continue
					}
					score := total + 0.4*lowest + 0.25*math.Sqrt(area(q)/(w*h))
					if score > bestScore && lowest > 0.15 && total > 0.3 {
						best, bestScore = q, score
					}
				}
			}
		}
	}
	if bestScore == 0 {
		return defaultCorners, false
	}

	for i := range best {
		best[i] = point{best[i].X / w, best[i].Y / h}
	}
	return refinePage(photo, best), true
}

func compareFloat(a, b float64) int {
	if a < b {
		return -1
	} else if a > b {
		return 1
	}
	return 0
}

func yAt(l line, x float64) float64 { return (l.rho - x*l.cos) / l.sin }
func xAt(l line, y float64) float64 { return (l.rho - y*l.sin) / l.cos }

// Look for the exact position of every side in a larger version of the photo.
func refinePage(photo *image.RGBA, q corners) corners {
	large := blurred(scaledTo(photo, refineSize))
	g := newGradient(large)
	w, h := float64(g.w), float64(g.h)
	reach := math.Ceil(1.7 * max(w, h) / detectSize)

	var sides [4]line
	for i := range q {
		a, b := point{q[i].X * w, q[i].Y * h}, point{q[(i+1)%4].X * w, q[(i+1)%4].Y * h}
		length := math.Hypot(b.X-a.X, b.Y-a.Y)
		nx, ny := -(b.Y-a.Y)/length, (b.X-a.X)/length
		sides[i] = line{cos: nx, sin: ny, rho: a.X*nx + a.Y*ny}

		// The distance from the old line at every position.
		var positions, offsets []float64
		for k := range 80 {
			t := 0.04 + 0.92*float64(k)/79
			best, bestOffset := 6.0, math.NaN()
			for offset := -reach; offset <= reach; offset++ {
				x := int(math.Round(a.X + t*(b.X-a.X) + offset*nx))
				y := int(math.Round(a.Y + t*(b.Y-a.Y) + offset*ny))
				if x < 1 || y < 1 || x >= g.w-1 || y >= g.h-1 {
					continue
				}
				j := y*g.w + x
				if dot := math.Abs(float64(g.dx[j])*nx + float64(g.dy[j])*ny); dot > best {
					best, bestOffset = dot, offset
				}
			}
			if !math.IsNaN(bestOffset) {
				positions, offsets = append(positions, (t-0.5)*length), append(offsets, bestOffset)
			}
		}
		if len(positions) < 30 {
			continue
		}

		// Ignore what is far away from most of the others, like fingers.
		slope, start := 0.0, median(offsets)
		for _, tolerance := range []float64{reach / 2, reach / 4, reach / 4} {
			var n, sx, sy, sxx, sxy float64
			for k, x := range positions {
				if y := offsets[k]; math.Abs(y-start-slope*x) <= max(1, tolerance) {
					n, sx, sy, sxx, sxy = n+1, sx+x, sy+y, sxx+x*x, sxy+x*y
				}
			}
			if divisor := n*sxx - sx*sx; n >= 20 && divisor > 1 {
				slope = (n*sxy - sx*sy) / divisor
				start = (sy - slope*sx) / n
			}
		}
		from := point{a.X + (start-slope*length/2)*nx, a.Y + (start-slope*length/2)*ny}
		to := point{b.X + (start+slope*length/2)*nx, b.Y + (start+slope*length/2)*ny}
		length = math.Hypot(to.X-from.X, to.Y-from.Y)
		nx, ny = -(to.Y-from.Y)/length, (to.X-from.X)/length
		sides[i] = line{cos: nx, sin: ny, rho: from.X*nx + from.Y*ny}
	}

	refined := q
	for i := range q {
		p, ok := sides[(i+3)%4].cross(sides[i])
		p = point{min(1, max(0, p.X/w)), min(1, max(0, p.Y/h))}
		if !ok || math.Hypot(p.X-q[i].X, p.Y-q[i].Y) > 0.03 {
			p = point{min(1, max(0, q[i].X)), min(1, max(0, q[i].Y))}
		}
		refined[i] = p
	}
	return refined
}

func median(values []float64) float64 {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	return sorted[len(sorted)/2]
}

// Whether the user could have meant this. Otherwise the page would be twisted.
func (q corners) isValid() bool {
	for i, p := range q {
		if !(p.X >= 0 && p.X <= 1 && p.Y >= 0 && p.Y <= 1) {
			return false
		}
		previous, next := q[(i+3)%4], q[(i+1)%4]
		if (next.X-p.X)*(previous.Y-p.Y)-(next.Y-p.Y)*(previous.X-p.X) <= 1e-4 {
			return false
		}
	}
	return true
}

// How much higher than wide the page really is. Sides that are farther away or
// that aren't seen from exactly above look shorter in the photo.
//
// See "Whiteboard scanning and image enhancement" by Zhang and He. The focal
// length isn't calculated from the corners like there because small mistakes would
// change it a lot, and it is nearly the same for the main camera of all phones.
func pageRatio(p corners, w float64, h float64) float64 {
	focal := 0.6 * math.Hypot(w, h)
	type vector [3]float64
	cross := func(a, b vector) vector {
		return vector{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
	}
	dot := func(a, b vector) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
	var m [4]vector
	for i := range p {
		m[i] = vector{(p[i].X - w/2) / focal, (p[i].Y - h/2) / focal, 1}
	}
	// The directions of the upper and left side in the room.
	diagonal := cross(m[0], m[2])
	k1 := dot(diagonal, m[3]) / dot(cross(m[1], m[2]), m[3])
	k3 := dot(diagonal, m[1]) / dot(cross(m[3], m[2]), m[1])
	var right, down vector
	for i := range 3 {
		right[i], down[i] = k1*m[1][i]-m[0][i], k3*m[3][i]-m[0][i]
	}
	ratio := math.Sqrt(dot(down, down) / dot(right, right))

	side := func(a, b int) float64 { return math.Hypot(p[a].X-p[b].X, p[a].Y-p[b].Y) }
	seen := (side(0, 3) + side(1, 2)) / (side(0, 1) + side(3, 2))
	if !(ratio > seen/2.5 && ratio < seen*2.5) {
		// The photo wasn't taken like that.
		return seen
	}
	return ratio
}

// Cut out the page as if it was photographed from exactly above.
func straighten(photo *image.RGBA, q corners) *image.RGBA {
	w, h := float64(photo.Rect.Dx()), float64(photo.Rect.Dy())
	var p corners
	for i := range q {
		p[i] = point{q[i].X * w, q[i].Y * h}
	}
	side := func(a, b int) float64 { return math.Hypot(p[a].X-p[b].X, p[a].Y-p[b].Y) }
	width, height := max(side(0, 1), side(3, 2)), max(side(0, 3), side(1, 2))
	ratio := pageRatio(p, w, h)
	// The rest is not exact, but this is almost always A4.
	if ratio > 1.33 && ratio < 1.53 {
		ratio = a4Ratio
	} else if ratio > 1/1.53 && ratio < 1/1.33 {
		ratio = 1 / a4Ratio
	}
	// Don't lose details in any direction.
	if height < width*ratio {
		height = width * ratio
	} else {
		width = height / ratio
	}
	scale := min(1, maxPageSize/max(width, height))
	tw, th := max(8, int(width*scale)), max(8, int(height*scale))

	// Paper is never completely flat, so the table would be visible at the edges.
	const trim = 0.004
	m := squareToQuad(p)
	target := image.NewRGBA(image.Rect(0, 0, tw, th))
	parallelRows(th, func(y int) {
		v := trim + (1-2*trim)*(float64(y)+0.5)/float64(th)
		for x := range tw {
			u := trim + (1-2*trim)*(float64(x)+0.5)/float64(tw)
			divisor := m[6]*u + m[7]*v + 1
			sx, sy := (m[0]*u+m[1]*v+m[2])/divisor-0.5, (m[3]*u+m[4]*v+m[5])/divisor-0.5
			sx, sy = min(w-1, max(0, sx)), min(h-1, max(0, sy))
			ix, iy := min(int(sx), photo.Rect.Dx()-2), min(int(sy), photo.Rect.Dy()-2)
			fx, fy := sx-float64(ix), sy-float64(iy)
			i := iy*photo.Stride + 4*ix
			j := y*target.Stride + 4*x
			for c := range 3 {
				top := float64(photo.Pix[i+c])*(1-fx) + float64(photo.Pix[i+c+4])*fx
				bottom := float64(photo.Pix[i+c+photo.Stride])*(1-fx) + float64(photo.Pix[i+c+photo.Stride+4])*fx
				target.Pix[j+c] = uint8(top*(1-fy) + bottom*fy + 0.5)
			}
			target.Pix[j+3] = 255
		}
	})
	return target
}

// The projection that maps the corners of a square with the size 1 to q.
func squareToQuad(q corners) [8]float64 {
	dx1, dx2, dx3 := q[1].X-q[2].X, q[3].X-q[2].X, q[0].X-q[1].X+q[2].X-q[3].X
	dy1, dy2, dy3 := q[1].Y-q[2].Y, q[3].Y-q[2].Y, q[0].Y-q[1].Y+q[2].Y-q[3].Y
	divisor := dx1*dy2 - dx2*dy1
	g, h := (dx3*dy2-dx2*dy3)/divisor, (dx1*dy3-dx3*dy1)/divisor
	return [8]float64{
		q[1].X - q[0].X + g*q[1].X, q[3].X - q[0].X + h*q[3].X, q[0].X,
		q[1].Y - q[0].Y + g*q[1].Y, q[3].Y - q[0].Y + h*q[3].Y, q[0].Y,
		g, h,
	}
}

// Turn the page clockwise in steps of 90 degrees.
func turned(source *image.RGBA, turns int) *image.RGBA {
	turns = (turns%4 + 4) % 4
	if turns == 0 {
		return source
	}
	w, h := source.Rect.Dx(), source.Rect.Dy()
	tw, th := w, h
	if turns%2 == 1 {
		tw, th = h, w
	}
	target := image.NewRGBA(image.Rect(0, 0, tw, th))
	parallelRows(th, func(y int) {
		for x := range tw {
			sx, sy := w-1-x, h-1-y
			switch turns {
			case 1:
				sx, sy = y, h-1-x
			case 3:
				sx, sy = w-1-y, x
			}
			copy(target.Pix[y*target.Stride+4*x:][:4], source.Pix[sy*source.Stride+4*sx:])
		}
	})
	return target
}

// Make the paper white everywhere, even with shadows and a yellow lamp. This
// changes the image.
func whiten(page *image.RGBA) {
	w, h := page.Rect.Dx(), page.Rect.Dy()
	cell := max(8, max(w, h)/64)
	cw, ch := (w+cell-1)/cell, (h+cell-1)/cell

	// The color of the paper in every part of the page. Most of it is not
	// covered by text.
	paper := make([][3]float64, cw*ch)
	parallelRows(ch, func(cy int) {
		for cx := range cw {
			var histogram [3][256]int
			count := 0
			for y := cy * cell; y < min(h, (cy+1)*cell); y += 2 {
				for x := cx * cell; x < min(w, (cx+1)*cell); x += 2 {
					i := y*page.Stride + 4*x
					for c := range 3 {
						histogram[c][page.Pix[i+c]]++
					}
					count++
				}
			}
			for c := range 3 {
				left := count * 15 / 100
				value := 255
				for ; value > 0 && left >= histogram[c][value]; value-- {
					left -= histogram[c][value]
				}
				paper[cy*cw+cx][c] = float64(value)
			}
		}
	})

	// Dark areas in photos and diagrams are not shadows.
	var all []float64
	for _, color := range paper {
		all = append(all, max(color[0], color[1], color[2]))
	}
	slices.Sort(all)
	lowest := max(40, 0.45*all[len(all)*9/10])
	around := func(start float64, combine func(old, new float64) float64, end func(value float64, count int) float64) {
		result := make([][3]float64, len(paper))
		for cy := range ch {
			for cx := range cw {
				for c := range 3 {
					value, count := start, 0
					for y := max(0, cy-1); y <= min(ch-1, cy+1); y++ {
						for x := max(0, cx-1); x <= min(cw-1, cx+1); x++ {
							value = combine(value, paper[y*cw+x][c])
							count++
						}
					}
					result[cy*cw+cx][c] = end(value, count)
				}
			}
		}
		paper = result
	}
	// Fill large letters without moving the edges of shadows.
	around(0, func(a, b float64) float64 { return max(a, b) }, func(value float64, _ int) float64 { return max(value, lowest) })
	around(255, func(a, b float64) float64 { return min(a, b) }, func(value float64, _ int) float64 { return value })
	around(0, func(a, b float64) float64 { return a + b }, func(sum float64, count int) float64 { return sum / float64(count) })

	parallelRows(h, func(y int) {
		py := min(float64(ch-1), max(0, (float64(y)+0.5)/float64(cell)-0.5))
		y0 := int(py)
		y1, fy := min(ch-1, y0+1), py-float64(y0)
		for x := range w {
			px := min(float64(cw-1), max(0, (float64(x)+0.5)/float64(cell)-0.5))
			x0 := int(px)
			x1, fx := min(cw-1, x0+1), px-float64(x0)
			i := y*page.Stride + 4*x
			for c := range 3 {
				white := (paper[y0*cw+x0][c]*(1-fx)+paper[y0*cw+x1][c]*fx)*(1-fy) +
					(paper[y1*cw+x0][c]*(1-fx)+paper[y1*cw+x1][c]*fx)*fy
				// Slightly more contrast than in the photo.
				value := (float64(page.Pix[i+c])/white - 0.12) / (0.92 - 0.12)
				page.Pix[i+c] = uint8(255*min(1, max(0, value)) + 0.5)
			}
		}
	})
}

func toGray(page *image.RGBA) *image.Gray {
	gray := image.NewGray(page.Rect)
	parallelRows(page.Rect.Dy(), func(y int) {
		for x := range page.Rect.Dx() {
			i := y*page.Stride + 4*x
			gray.Pix[y*gray.Stride+x] = uint8((299*int(page.Pix[i]) + 587*int(page.Pix[i+1]) + 114*int(page.Pix[i+2]) + 500) / 1000)
		}
	})
	return gray
}
