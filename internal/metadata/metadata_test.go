package metadata

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"kindlescreensaver/internal/library"
	"kindlescreensaver/internal/store"
)

func TestResolveExportCoverAndCache(t *testing.T) {
	var body []byte
	{
		f, err := os.CreateTemp(t.TempDir(), "cover")
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 40, 60))
		for y := 0; y < 60; y++ {
			for x := 0; x < 40; x++ {
				img.Set(x, y, color.RGBA{R: 120, G: uint8(y * 3), B: 40, A: 255})
			}
		}
		if err := jpeg.Encode(f, img, nil); err != nil {
			t.Fatal(err)
		}
		f.Close()
		body, err = os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(body)
	}))
	defer srv.Close()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	b := library.Book{ID: "asin:A1", ASIN: "A1", Title: "Book", Status: "read", Confidence: "explicit", CoverURL: srv.URL + "/cover.jpg", FirstImported: now, LastImported: now}
	if err := st.UpsertBooks(context.Background(), []library.Book{b}); err != nil {
		t.Fatal(err)
	}
	r := New()
	r.Delay = 0
	report, err := r.ResolveAll(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	if report.Resolved != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	books, _ := st.Books(context.Background())
	if books[0].CoverPath == "" {
		t.Fatal("cover path not stored")
	}
	if _, err := os.Stat(books[0].CoverPath); err != nil {
		t.Fatal(err)
	}
	report, err = r.ResolveAll(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	if report.Cached != 1 {
		t.Fatalf("expected cache hit, got %+v", report)
	}
}
