package render

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"

	"golang.org/x/image/draw"
	"kindlescreensaver/internal/library"
	"kindlescreensaver/internal/store"
)

const (
	Width          = 1920
	Height         = 1080
	ImageCount     = 12
	DefaultColumns = 16
	DefaultRows    = 6
)

type Result struct {
	Directory string `json:"directory"`
	ZIPPath   string `json:"zip_path"`
	Images    int    `json:"images"`
	Books     int    `json:"books"`
	Columns   int    `json:"columns"`
	Rows      int    `json:"rows"`
}

func Generate(ctx context.Context, st *store.Store, output string, seed uint64) (Result, error) {
	books, err := st.Books(ctx)
	if err != nil {
		return Result{}, err
	}
	var shown []library.Book
	for _, b := range books {
		if b.Displayable() {
			if _, e := os.Stat(b.CoverPath); e == nil {
				shown = append(shown, b)
			}
		}
	}
	if len(shown) == 0 {
		return Result{}, fmt.Errorf("no completed books with resolved covers")
	}
	sort.Slice(shown, func(i, j int) bool { return shown[i].ID < shown[j].ID })
	cols, rows := grid(len(shown))
	capacity := cols * rows
	assign := assignments(shown, capacity, seed)
	decoded := make(map[string]image.Image, len(shown))
	for _, b := range shown {
		if _, ok := decoded[b.CoverPath]; ok {
			continue
		}
		f, e := os.Open(b.CoverPath)
		if e != nil {
			continue
		}
		src, _, e := image.Decode(f)
		f.Close()
		if e == nil {
			decoded[b.CoverPath] = src
		}
	}
	parent := filepath.Dir(output)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Result{}, err
	}
	stage, err := os.MkdirTemp(parent, ".kindlewall-render-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(stage)
	for i := 0; i < ImageCount; i++ {
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		default:
		}
		canvas := image.NewRGBA(image.Rect(0, 0, Width, Height))
		draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.Black}, image.Point{}, draw.Src)
		for pos, b := range assign[i] {
			src, ok := decoded[b.CoverPath]
			if !ok {
				continue
			}
			tile := tileRect(pos, cols, rows)
			drawCover(canvas, tile, src)
		}
		name := filepath.Join(stage, fmt.Sprintf("kindle-wall-%02d.jpg", i+1))
		f, e := os.Create(name)
		if e != nil {
			return Result{}, e
		}
		e = jpeg.Encode(f, canvas, &jpeg.Options{Quality: 90})
		ce := f.Close()
		if e != nil {
			return Result{}, e
		}
		if ce != nil {
			return Result{}, ce
		}
	}
	if err := os.RemoveAll(output); err != nil {
		return Result{}, err
	}
	if err := os.Rename(stage, output); err != nil {
		return Result{}, err
	}
	zipPath := output + ".zip"
	if err := writeZIP(output, zipPath); err != nil {
		return Result{}, err
	}
	return Result{Directory: output, ZIPPath: zipPath, Images: ImageCount, Books: len(shown), Columns: cols, Rows: rows}, nil
}

func grid(n int) (int, int) {
	need := int(math.Ceil(float64(n) / ImageCount))
	if need <= DefaultColumns*DefaultRows {
		return DefaultColumns, DefaultRows
	}
	bestC, bestR := DefaultColumns, DefaultRows
	bestScore := math.MaxFloat64
	for r := DefaultRows; r <= 100; r++ {
		c := int(math.Ceil(float64(need) / float64(r)))
		if c < DefaultColumns {
			c = DefaultColumns
		}
		ratio := float64(c) / float64(r)
		score := math.Abs(ratio-(8.0/3.0)) + float64(c*r-need)*0.0001
		if score < bestScore {
			bestScore, bestC, bestR = score, c, r
		}
	}
	return bestC, bestR
}

func assignments(books []library.Book, capacity int, seed uint64) [][]library.Book {
	if seed == 0 {
		h := sha256.New()
		for _, b := range books {
			h.Write([]byte(b.ID))
			h.Write([]byte{0})
		}
		seed = binary.LittleEndian.Uint64(h.Sum(nil)[:8])
	}
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	pool := append([]library.Book(nil), books...)
	r.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	out := make([][]library.Book, ImageCount)
	total := capacity * ImageCount
	for i := 0; i < total; i++ {
		if i > 0 && i%len(pool) == 0 {
			r.Shuffle(len(pool), func(a, b int) { pool[a], pool[b] = pool[b], pool[a] })
		}
		out[i/capacity] = append(out[i/capacity], pool[i%len(pool)])
	}
	return out
}

func tileRect(pos, cols, rows int) image.Rectangle {
	x0 := pos % cols * Width / cols
	x1 := (pos%cols + 1) * Width / cols
	y0 := pos / cols * Height / rows
	y1 := (pos/cols + 1) * Height / rows
	return image.Rect(x0, y0, x1, y1)
}
func drawCover(dst *image.RGBA, rect image.Rectangle, src image.Image) {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	tw, th := rect.Dx(), rect.Dy()
	scale := math.Max(float64(tw)/float64(sw), float64(th)/float64(sh))
	cw, ch := float64(tw)/scale, float64(th)/scale
	sx := sb.Min.X + (sw-int(cw))/2
	sy := sb.Min.Y + (sh-int(ch))/2
	crop := image.Rect(sx, sy, sx+int(cw), sy+int(ch)).Intersect(sb)
	draw.CatmullRom.Scale(dst, rect, src, crop, draw.Over, nil)
}
func writeZIP(dir, path string) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	for i := 1; i <= ImageCount; i++ {
		name := fmt.Sprintf("kindle-wall-%02d.jpg", i)
		in, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			zw.Close()
			f.Close()
			return err
		}
		w, err := zw.Create(name)
		if err == nil {
			_, err = io.Copy(w, in)
		}
		in.Close()
		if err != nil {
			zw.Close()
			f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
