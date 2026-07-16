package metadata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kindlescreensaver/internal/library"
	"kindlescreensaver/internal/store"
)

type Resolver struct {
	Client *http.Client
	Delay  time.Duration
}
type Report struct{ Resolved, Cached, Missing int }

func New() *Resolver {
	return &Resolver{Client: &http.Client{Timeout: 15 * time.Second}, Delay: 120 * time.Millisecond}
}

func (r *Resolver) ResolveAll(ctx context.Context, st *store.Store) (Report, error) {
	books, err := st.Books(ctx)
	if err != nil {
		return Report{}, err
	}
	var report Report
	for _, b := range books {
		if b.Status != "read" || b.Excluded {
			continue
		}
		if b.CoverPath != "" {
			if _, err := os.Stat(b.CoverPath); err == nil {
				report.Cached++
				continue
			}
		}
		coverURL, source := b.CoverURL, "export"
		if coverURL == "" {
			coverURL, source = r.lookup(ctx, b)
		}
		if coverURL == "" {
			report.Missing++
			continue
		}
		path, err := r.download(ctx, st.DataDir, b.ID, coverURL)
		if err != nil {
			report.Missing++
			continue
		}
		if err := st.SetCover(ctx, b.ID, coverURL, path, source); err != nil {
			return report, err
		}
		report.Resolved++
		if r.Delay > 0 {
			select {
			case <-ctx.Done():
				return report, ctx.Err()
			case <-time.After(r.Delay):
			}
		}
	}
	return report, nil
}

func (r *Resolver) lookup(ctx context.Context, b library.Book) (string, string) {
	if b.ISBN != "" {
		if u := r.openLibraryISBN(ctx, b.ISBN); u != "" {
			return u, "openlibrary"
		}
	}
	if u := r.openLibrarySearch(ctx, b); u != "" {
		return u, "openlibrary"
	}
	if u := r.googleBooks(ctx, b); u != "" {
		return u, "google-books"
	}
	return "", ""
}

func (r *Resolver) openLibraryISBN(ctx context.Context, isbn string) string {
	u := "https://covers.openlibrary.org/b/isbn/" + url.PathEscape(strings.ReplaceAll(isbn, "-", "")) + "-L.jpg?default=false"
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
	resp, err := r.Client.Do(req)
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return u
		}
	}
	return ""
}
func (r *Resolver) openLibrarySearch(ctx context.Context, b library.Book) string {
	q := url.Values{"title": {b.Title}, "author": {b.Author}, "limit": {"1"}, "fields": {"cover_i"}}
	var payload struct {
		Docs []struct {
			CoverID int `json:"cover_i"`
		} `json:"docs"`
	}
	if !r.getJSON(ctx, "https://openlibrary.org/search.json?"+q.Encode(), &payload) || len(payload.Docs) == 0 || payload.Docs[0].CoverID == 0 {
		return ""
	}
	return fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", payload.Docs[0].CoverID)
}
func (r *Resolver) googleBooks(ctx context.Context, b library.Book) string {
	query := strings.TrimSpace("intitle:" + b.Title + " inauthor:" + b.Author)
	if b.ISBN != "" {
		query = "isbn:" + b.ISBN
	}
	q := url.Values{"q": {query}, "maxResults": {"1"}, "printType": {"books"}}
	var payload struct {
		Items []struct {
			VolumeInfo struct {
				ImageLinks map[string]string `json:"imageLinks"`
			} `json:"volumeInfo"`
		} `json:"items"`
	}
	if !r.getJSON(ctx, "https://www.googleapis.com/books/v1/volumes?"+q.Encode(), &payload) || len(payload.Items) == 0 {
		return ""
	}
	links := payload.Items[0].VolumeInfo.ImageLinks
	for _, k := range []string{"extraLarge", "large", "medium", "small", "thumbnail", "smallThumbnail"} {
		if u := links[k]; u != "" {
			return strings.Replace(u, "http://", "https://", 1)
		}
	}
	return ""
}
func (r *Resolver) getJSON(ctx context.Context, u string, out any) bool {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := r.Client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out) == nil
}

func (r *Resolver) download(ctx context.Context, dataDir, id, u string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("cover returned %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", fmt.Errorf("empty cover")
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(b)); err != nil {
		return "", fmt.Errorf("invalid cover: %w", err)
	}
	h := sha256.Sum256([]byte(id))
	path := filepath.Join(dataDir, "covers", hex.EncodeToString(h[:12])+".img")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}
