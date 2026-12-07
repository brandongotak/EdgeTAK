package elevation

import (
	"bytes"
	"container/list"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Terrain turns the stored DTED into web map elevation tiles for the
// console's 3D view, so 3D terrain works without internet. Tiles are
// Terrarium PNGs (height = R*256 + G + B/256 - 32768 metres), 256 pixels
// square in Web Mercator. Places without DTED are sea level.
//
// Each zoom uses the coarsest level that's detailed enough (level 0 when
// zoomed out, level 2 close in), and a finer level stands in, thinned out,
// where the coarser one isn't loaded. Thinned tiles read only the columns
// they keep, so a zoomed-out view over level 2 tiles stays cheap.
type Terrain struct {
	Store  *Store
	Budget int64 // bytes of heights kept in memory; 0 means 128 MB

	mu     sync.Mutex
	gen    int64
	built  bool
	index  map[[2]int][]int // cell (lat, lon) -> levels stored, ascending
	lru    *list.List       // of *gridEntry, most recent first
	grids  map[string]*list.Element
	used   int64
	pngs   map[string][]byte
	pngLen int
	flat   []byte
}

// TerrainMaxZoom is the deepest zoom served: about DTED level 2's spacing.
const TerrainMaxZoom = 12

const (
	dataStart = 80 + 648 + 2700 // the UHL, DSI and ACC records come first
	tilePx    = 256
	maxPNGs   = 32 << 20
)

// The samples along a one-degree side for each level, at mid latitudes.
var levelRows = [3]int{121, 1201, 3601}

type grid struct {
	lat, lon   int     // south-west corner
	cols, rows int     // samples west to east, south to north
	h          []int16 // h[c*rows+r]
}

type gridEntry struct {
	key string
	g   *grid // nil when the file couldn't be read
}

func (g *grid) bytes() int64 { return int64(len(g.h))*2 + 64 }

// at is the height at fractions (fx east, fy north) across the cell.
func (g *grid) at(fx, fy float64) float64 {
	x, y := fx*float64(g.cols-1), fy*float64(g.rows-1)
	x0, y0 := min(int(x), g.cols-2), min(int(y), g.rows-2)
	x0, y0 = max(x0, 0), max(y0, 0)
	dx, dy := x-float64(x0), y-float64(y0)
	h := func(c, r int) float64 { return float64(g.h[c*g.rows+r]) }
	s := h(x0, y0)*(1-dx) + h(x0+1, y0)*dx
	n := h(x0, y0+1)*(1-dx) + h(x0+1, y0+1)*dx
	return s*(1-dy) + n*dy
}

// readGrid reads a DTED file's heights, keeping every step-th column and
// row (but always both edges).
func readGrid(r io.ReaderAt, step int) (*grid, error) {
	hdr := make([]byte, headerLen)
	if _, err := r.ReadAt(hdr, 0); err != nil {
		return nil, err
	}
	_, lat, lon, err := ParseHeader(hdr)
	if err != nil {
		return nil, err
	}
	cols, err1 := strconv.Atoi(strings.TrimSpace(string(hdr[47:51])))
	rows, err2 := strconv.Atoi(strings.TrimSpace(string(hdr[51:55])))
	if err1 != nil || err2 != nil || cols < 2 || rows < 2 || cols > 3601 || rows > 3601 {
		return nil, errors.New("bad DTED grid size")
	}
	step = max(step, 1)
	nc, nr := max((cols-1)/step+1, 2), max((rows-1)/step+1, 2)
	g := &grid{lat: lat, lon: lon, cols: nc, rows: nr, h: make([]int16, nc*nr)}
	rec := 8 + rows*2 + 4
	buf := make([]byte, rec)
	for c := range nc {
		src := c * (cols - 1) / (nc - 1)
		if _, err := r.ReadAt(buf, int64(dataStart+src*rec)); err != nil {
			return nil, fmt.Errorf("DTED data: %w", err)
		}
		if buf[0] != 0xAA {
			return nil, errors.New("bad DTED data record")
		}
		for i := range nr {
			v := binary.BigEndian.Uint16(buf[8+(i*(rows-1)/(nr-1))*2:])
			h := int16(v & 0x7fff) // signed magnitude
			if v&0x8000 != 0 {
				h = -h
			}
			if h == -32767 { // no data
				h = 0
			}
			g.h[c*nr+i] = h
		}
	}
	return g, nil
}

// refresh rebuilds the index when tiles changed. Call with t.mu held.
func (t *Terrain) refresh() {
	gen := t.Store.Generation()
	if t.built && gen == t.gen {
		return
	}
	t.gen, t.built = gen, true
	t.index = map[[2]int][]int{}
	for _, tile := range t.Store.Tiles() {
		k := [2]int{tile.Lat, tile.Lon}
		t.index[k] = append(t.index[k], tile.Level)
	}
	for _, l := range t.index {
		sort.Ints(l)
	}
	t.lru, t.grids, t.used = list.New(), map[string]*list.Element{}, 0
	t.pngs, t.pngLen = map[string][]byte{}, 0
}

// Version changes whenever the tiles do, so URLs can carry it.
func (t *Terrain) Version() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.refresh()
	return t.gen
}

// Bounds is the area the stored tiles cover (west, south, east, north),
// and how many one-degree cells that is; zero cells means no terrain.
func (t *Terrain) Bounds() (cells int, w, s, e, n float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.refresh()
	first := true
	for k := range t.index {
		la, lo := float64(k[0]), float64(k[1])
		if first {
			w, s, e, n, first = lo, la, lo+1, la+1, false
		}
		w, s, e, n = min(w, lo), min(s, la), max(e, lo+1), max(n, la+1)
	}
	return len(t.index), w, s, e, n
}

// cell returns the heights for one cell at about target samples a side,
// or nil.
func (t *Terrain) cell(lat, lon, target int) *grid {
	levels := t.index[[2]int{lat, lon}]
	if len(levels) == 0 {
		return nil
	}
	level := levels[len(levels)-1]
	for _, l := range levels {
		if levelRows[l] >= target {
			level = l
			break
		}
	}
	step := max(1, (levelRows[level]-1)/(target-1))
	key := fmt.Sprintf("%s@%d", RelPath(level, lat, lon), step)
	if el, ok := t.grids[key]; ok {
		t.lru.MoveToFront(el)
		return el.Value.(*gridEntry).g
	}
	e := &gridEntry{key: key}
	if f, err := os.Open(filepath.Join(t.Store.Dir, filepath.FromSlash(RelPath(level, lat, lon)))); err == nil {
		e.g, _ = readGrid(f, step)
		f.Close()
	}
	t.grids[key] = t.lru.PushFront(e)
	if e.g != nil {
		t.used += e.g.bytes()
	}
	budget := t.Budget
	if budget <= 0 {
		budget = 128 << 20
	}
	for t.used > budget && t.lru.Len() > 1 {
		old := t.lru.Back()
		oe := old.Value.(*gridEntry)
		t.lru.Remove(old)
		delete(t.grids, oe.key)
		if oe.g != nil {
			t.used -= oe.g.bytes()
		}
	}
	return e.g
}

// ErrTileRange is a tile outside the zoom levels or the world.
var ErrTileRange = errors.New("no such terrain tile")

// Tile renders one terrain tile as a PNG.
func (t *Terrain) Tile(z, x, y int) ([]byte, error) {
	if z < 0 || z > TerrainMaxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		return nil, ErrTileRange
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.refresh()
	key := fmt.Sprintf("%d/%d/%d", z, x, y)
	if b, ok := t.pngs[key]; ok {
		return b, nil
	}
	target := levelRows[2]
	switch {
	case z <= 8:
		target = levelRows[0]
	case z <= 10:
		target = levelRows[1]
	}
	n := float64(int(1) << z)
	img := image.NewNRGBA(image.Rect(0, 0, tilePx, tilePx))
	found := false
	cells := map[[2]int]*grid{}
	for py := range tilePx {
		lat := mercLat((float64(y) + (float64(py)+0.5)/tilePx) / n)
		cl := int(math.Floor(lat))
		for px := range tilePx {
			lon := (float64(x)+(float64(px)+0.5)/tilePx)/n*360 - 180
			co := int(math.Floor(lon))
			k := [2]int{cl, co}
			g, ok := cells[k]
			if !ok {
				g = t.cell(cl, co, target)
				cells[k] = g
			}
			h := 0.0
			if g != nil {
				h, found = g.at(lon-float64(co), lat-float64(cl)), true
			}
			v := h + 32768
			i := py*img.Stride + px*4
			img.Pix[i] = uint8(int(v) >> 8)
			img.Pix[i+1] = uint8(int(v))
			img.Pix[i+2] = uint8((v - math.Floor(v)) * 256)
			img.Pix[i+3] = 255
		}
	}
	if !found {
		return t.flatTile(), nil
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if t.pngLen+len(b) > maxPNGs {
		t.pngs, t.pngLen = map[string][]byte{}, 0
	}
	t.pngs[key] = b
	t.pngLen += len(b)
	return b, nil
}

// flatTile is a sea-level tile. Call with t.mu held.
func (t *Terrain) flatTile() []byte {
	if t.flat == nil {
		img := image.NewNRGBA(image.Rect(0, 0, tilePx, tilePx))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+3] = 128, 255
		}
		var buf bytes.Buffer
		png.Encode(&buf, img)
		t.flat = buf.Bytes()
	}
	return t.flat
}

// mercLat is the latitude at a fraction of the way down a Web Mercator map.
func mercLat(f float64) float64 {
	return math.Atan(math.Sinh(math.Pi*(1-2*f))) * 180 / math.Pi
}
