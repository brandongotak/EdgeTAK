package elevation

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"math"
	"testing"
)

// fullTile makes a level 0 DTED tile (121 x 121) whose height is height(c, r)
// for column c (west to east) and row r (south to north).
func fullTile(lat, lon int, height func(c, r int) int) []byte {
	b := Tile0(0, lat, lon)[:headerLen]
	copy(b[47:55], "01210121")
	b = append(b, make([]byte, dataStart-headerLen)...)
	for c := range 121 {
		rec := make([]byte, 8+121*2+4)
		rec[0] = 0xAA
		for r := range 121 {
			h := height(c, r)
			v := uint16(h)
			if h < 0 {
				v = uint16(-h) | 0x8000
			}
			binary.BigEndian.PutUint16(rec[8+r*2:], v)
		}
		b = append(b, rec...)
	}
	return b
}

func tileXY(z int, lat, lon float64) (x, y int, fx, fy float64) {
	n := math.Exp2(float64(z))
	xf := (lon + 180) / 360 * n
	r := lat * math.Pi / 180
	yf := (1 - math.Log(math.Tan(r)+1/math.Cos(r))/math.Pi) / 2 * n
	return int(xf), int(yf), xf - math.Floor(xf), yf - math.Floor(yf)
}

func heightAt(t *testing.T, b []byte, fx, fy float64) float64 {
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r, g, bl, _ := img.At(int(fx*256), int(fy*256)).RGBA()
	return float64(r>>8)*256 + float64(g>>8) + float64(bl>>8)/256 - 32768
}

func TestTerrainTiles(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	// Heights climb 10 m per column eastward, and one dip below sea level.
	data := fullTile(38, -78, func(c, r int) int {
		if c == 0 && r == 0 {
			return -20
		}
		return 10 * c
	})
	if _, err := s.Add(data); err != nil {
		t.Fatal(err)
	}
	tr := &Terrain{Store: s}
	if n, w, so, e, no := tr.Bounds(); n != 1 || w != -78 || so != 38 || e != -77 || no != 39 {
		t.Fatalf("bounds = %d %v %v %v %v", n, w, so, e, no)
	}
	for _, z := range []int{8, 10, 12} {
		// Half way across the cell: column 60, so 600 m.
		lat, lon := 38.5, -77.5
		x, y, fx, fy := tileXY(z, lat, lon)
		b, err := tr.Tile(z, x, y)
		if err != nil {
			t.Fatal(err)
		}
		if h := heightAt(t, b, fx, fy); math.Abs(h-600) > 15 {
			t.Errorf("zoom %d: height %v, want about 600", z, h)
		}
	}
	// Outside the stored cell: sea level.
	x, y, fx, fy := tileXY(10, 10, 10)
	b, _ := tr.Tile(10, x, y)
	if h := heightAt(t, b, fx, fy); h != 0 {
		t.Errorf("no data height = %v", h)
	}
	if _, err := tr.Tile(13, 0, 0); err != ErrTileRange {
		t.Errorf("zoom 13 = %v", err)
	}
	if _, err := tr.Tile(3, 8, 0); err != ErrTileRange {
		t.Errorf("x out of range = %v", err)
	}

	// Removing the tile changes the version and flattens the terrain.
	v := tr.Version()
	if err := s.Delete(RelPath(0, 38, -78)); err != nil {
		t.Fatal(err)
	}
	if tr.Version() == v {
		t.Error("version unchanged after delete")
	}
	x, y, fx, fy = tileXY(10, 38.5, -77.5)
	b, _ = tr.Tile(10, x, y)
	if h := heightAt(t, b, fx, fy); h != 0 {
		t.Errorf("after delete height = %v", h)
	}
}

func TestReadGridThinned(t *testing.T) {
	data := fullTile(1, 2, func(c, r int) int { return c*100 + r })
	g, err := readGrid(bytes.NewReader(data), 10)
	if err != nil {
		t.Fatal(err)
	}
	if g.cols != 13 || g.rows != 13 || g.lat != 1 || g.lon != 2 {
		t.Fatalf("grid %dx%d at %d,%d", g.cols, g.rows, g.lat, g.lon)
	}
	// Corners are kept exactly.
	for _, tc := range []struct{ fx, fy, want float64 }{{0, 0, 0}, {1, 1, 12120}, {1, 0, 12000}, {0, 1, 120}} {
		if h := g.at(tc.fx, tc.fy); h != tc.want {
			t.Errorf("at(%v,%v) = %v, want %v", tc.fx, tc.fy, h, tc.want)
		}
	}
	if _, err := readGrid(bytes.NewReader(data[:dataStart+100]), 1); err == nil {
		t.Error("truncated tile read without error")
	}
}
