package render

import (
	"archive/zip"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kindlescreensaver/internal/library"
	"kindlescreensaver/internal/store"
)

func TestAssignmentsAreBalancedAndComplete(t *testing.T) {
	books := make([]library.Book, 137)
	for i := range books {
		books[i].ID = string(rune(i + 1))
	}
	cols, rows := grid(len(books))
	a := assignments(books, cols*rows, 42)
	counts := map[string]int{}
	for _, slide := range a {
		for _, b := range slide {
			counts[b.ID]++
		}
	}
	if len(counts) != len(books) {
		t.Fatalf("represented %d/%d books", len(counts), len(books))
	}
	min, max := 100000, 0
	for _, n := range counts {
		if n < min {
			min = n
		}
		if n > max {
			max = n
		}
	}
	if max-min > 1 {
		t.Fatalf("unbalanced repeat counts: %d..%d", min, max)
	}
}

func TestGenerateTwelveHDImagesAndZIP(t *testing.T) {
	data := t.TempDir()
	st, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	var books []library.Book
	for i, c := range []color.RGBA{{200, 20, 20, 255}, {20, 200, 20, 255}, {20, 20, 200, 255}} {
		path := filepath.Join(data, "cover"+string(rune('a'+i))+".jpg")
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		img := image.NewRGBA(image.Rect(0, 0, 20, 30))
		for y := 0; y < 30; y++ {
			for x := 0; x < 20; x++ {
				img.Set(x, y, c)
			}
		}
		jpeg.Encode(f, img, nil)
		f.Close()
		id := string(rune('A' + i))
		books = append(books, library.Book{ID: "asin:" + id, ASIN: id, Title: "Book " + id, Status: "read", Confidence: "explicit", CoverPath: path, FirstImported: now, LastImported: now})
	}
	if err := st.UpsertBooks(context.Background(), books); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(data, "output")
	result, err := Generate(context.Background(), st, out, 7)
	if err != nil {
		t.Fatal(err)
	}
	if result.Images != 12 || result.Books != 3 {
		t.Fatalf("unexpected result: %+v", result)
	}
	for i := 1; i <= 12; i++ {
		path := filepath.Join(out, formatName(i))
		f, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		cfg, _, e := image.DecodeConfig(f)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
		if cfg.Width != 1920 || cfg.Height != 1080 {
			t.Fatalf("%s is %dx%d", path, cfg.Width, cfg.Height)
		}
	}
	zr, err := zip.OpenReader(result.ZIPPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if len(zr.File) != 12 {
		t.Fatalf("zip has %d files", len(zr.File))
	}
}

func formatName(i int) string {
	if i < 10 {
		return "kindle-wall-0" + string(rune('0'+i)) + ".jpg"
	}
	return "kindle-wall-" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ".jpg"
}
