// Package proximity indexes frozen geographic inputs without consulting live data.
package proximity

import (
	"math"
	"sort"
)

type Point struct{ Latitude, Longitude float64 }
type node struct {
	v           [3]float64
	id, axis    int
	left, right *node
}
type Tree struct {
	root *node
	size int
}
type indexed struct {
	v  [3]float64
	id int
}

func Valid(p Point) bool {
	return !math.IsNaN(p.Latitude) && !math.IsInf(p.Latitude, 0) && !math.IsNaN(p.Longitude) && !math.IsInf(p.Longitude, 0) && math.Abs(p.Latitude) <= 90 && math.Abs(p.Longitude) <= 180 && (p.Latitude != 0 || p.Longitude != 0)
}
func unit(p Point) [3]float64 {
	a, b := p.Latitude*math.Pi/180, p.Longitude*math.Pi/180
	return [3]float64{math.Cos(a) * math.Cos(b), math.Cos(a) * math.Sin(b), math.Sin(a)}
}
func New(points []Point) *Tree {
	values := make([]indexed, 0, len(points))
	for i, p := range points {
		if Valid(p) {
			values = append(values, indexed{unit(p), i})
		}
	}
	var build func([]indexed, int) *node
	build = func(v []indexed, depth int) *node {
		if len(v) == 0 {
			return nil
		}
		axis := depth % 3
		sort.Slice(v, func(i, j int) bool {
			if v[i].v[axis] == v[j].v[axis] {
				return v[i].id < v[j].id
			}
			return v[i].v[axis] < v[j].v[axis]
		})
		m := len(v) / 2
		return &node{v: v[m].v, id: v[m].id, axis: axis, left: build(v[:m], depth+1), right: build(v[m+1:], depth+1)}
	}
	return &Tree{build(values, 0), len(values)}
}
func squared(a, b [3]float64) float64 {
	s := 0.0
	for i := range a {
		d := a[i] - b[i]
		s += d * d
	}
	return s
}

// Nearest returns the original input index. Chord order equals great-circle
// distance order on a sphere, including the dateline and polar regions.
func (t *Tree) Nearest(p Point) (int, bool) {
	if t == nil || t.root == nil || !Valid(p) {
		return 0, false
	}
	q := unit(p)
	best := math.Inf(1)
	id := -1
	var visit func(*node)
	visit = func(n *node) {
		if n == nil {
			return
		}
		d := squared(q, n.v)
		if d < best || d == best && n.id < id {
			best = d
			id = n.id
		}
		delta := q[n.axis] - n.v[n.axis]
		near, far := n.left, n.right
		if delta > 0 {
			near, far = far, near
		}
		visit(near)
		if delta*delta <= best+1e-25 {
			visit(far)
		}
	}
	visit(t.root)
	return id, id >= 0
}

// Within visits only candidates inside the supplied angular radius. Callers
// retain their own original distance function and boundary policy for output.
func (t *Tree) Within(p Point, angle float64, fn func(int)) {
	if t == nil || !Valid(p) || angle < 0 || math.IsNaN(angle) {
		return
	}
	q := unit(p)
	r := 2 * math.Sin(math.Min(math.Pi, angle)/2)
	limit := r*r + 1e-14 // conservative candidate envelope; callers retain exact boundary tests
	var visit func(*node)
	visit = func(n *node) {
		if n == nil {
			return
		}
		if squared(q, n.v) <= limit+1e-25 {
			fn(n.id)
		}
		delta := q[n.axis] - n.v[n.axis]
		if delta <= 0 {
			visit(n.left)
			if delta*delta <= limit+1e-25 {
				visit(n.right)
			}
		} else {
			visit(n.right)
			if delta*delta <= limit+1e-25 {
				visit(n.left)
			}
		}
	}
	visit(t.root)
}
