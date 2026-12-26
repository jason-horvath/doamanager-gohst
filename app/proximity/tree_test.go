package proximity

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

func arc(a, b Point) float64 {
	x, y := a.Latitude*math.Pi/180, b.Latitude*math.Pi/180
	h := math.Pow(math.Sin((y-x)/2), 2) + math.Cos(x)*math.Cos(y)*math.Pow(math.Sin((b.Longitude-a.Longitude)*math.Pi/360), 2)
	return 2 * math.Atan2(math.Sqrt(h), math.Sqrt(math.Max(0, 1-h)))
}
func TestSphereIndexMatchesBruteForce(t *testing.T) {
	r := rand.New(rand.NewSource(92026))
	points := []Point{{40, -74}, {40, -74}, {0, 179.9}, {0, -179.9}, {89.99, 45}, {-89.99, 80}, {0, 0}, {math.NaN(), 1}, {100, 2}, {0, 12}, {12, 0}}
	for i := 0; i < 13000; i++ {
		points = append(points, Point{r.Float64()*178 - 89, r.Float64()*360 - 180})
	}
	tree := New(points)
	start := time.Now()
	for n := 0; n < 2500; n++ {
		q := Point{r.Float64()*180 - 90, r.Float64()*360 - 180}
		got, ok := tree.Nearest(q)
		if !ok {
			t.Fatal("Missing nearest")
		}
		if n < 80 {
			want := -1
			best := math.Inf(1)
			for i, p := range points {
				if !Valid(p) {
					continue
				}
				d := arc(q, p)
				if d < best {
					best = d
					want = i
				}
			}
			if math.Abs(arc(q, points[got])-arc(q, points[want])) > 1e-10 {
				t.Fatal("Wrong nearest", got, want)
			}
			inside := map[int]bool{}
			tree.Within(q, .01, func(i int) { inside[i] = true })
			for i, p := range points {
				if Valid(p) && (arc(q, p) <= .01) != inside[i] {
					t.Fatal("Radius membership differs", i)
				}
			}
		}
	}
	for _, q := range []Point{{0, 180}, {0, -180}, {90, 0}, {-90, 0}, {0, 12}, {12, 0}, {-40, 120}} {
		i, ok := tree.Nearest(q)
		if !ok || !Valid(points[i]) {
			t.Fatal(q)
		}
	}
	i, _ := tree.Nearest(Point{40, -74})
	if i != 0 {
		t.Fatal("Coincident tie did not retain original identity", i)
	}
	t.Logf("2500 nearest probes over 13000+ frozen points, plus independent all-pairs/radius oracles: %s", time.Since(start))
}
func TestInvalidAndFarAwayTargets(t *testing.T) {
	tree := New([]Point{{40, -74}})
	if _, ok := tree.Nearest(Point{-35, 140}); !ok {
		t.Fatal("Nearest search incorrectly capped at 500 miles")
	}
	if _, ok := tree.Nearest(Point{0, 0}); ok {
		t.Fatal("Source missing-coordinate sentinel accepted")
	}
	if _, ok := New(nil).Nearest(Point{40, -75}); ok {
		t.Fatal("Empty target set returned a match")
	}
}
