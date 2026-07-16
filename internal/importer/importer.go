package importer

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kindlescreensaver/internal/library"
	"kindlescreensaver/internal/store"
)

const CompletionThreshold = 95.0

type Report struct {
	Files      int      `json:"files"`
	Recognized int      `json:"recognized"`
	Completed  int      `json:"completed"`
	Explicit   int      `json:"explicit"`
	Inferred   int      `json:"inferred"`
	Unresolved int      `json:"unresolved"`
	Warnings   []string `json:"warnings,omitempty"`
}

type candidate struct {
	ASIN, ISBN, Title, Author, Status, CoverURL string
	Progress                                    float64
	ReadAt                                      time.Time
}

func Import(ctx context.Context, st *store.Store, path string) (Report, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return Report{}, fmt.Errorf("open Amazon export: %w", err)
	}
	defer zr.Close()
	return importZip(ctx, st, filepath.Base(path), zr.File)
}

func ImportReader(ctx context.Context, st *store.Store, name string, r io.ReaderAt, size int64) (Report, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Report{}, fmt.Errorf("open Amazon export: %w", err)
	}
	return importZip(ctx, st, name, zr.File)
}

func importZip(ctx context.Context, st *store.Store, name string, files []*zip.File) (Report, error) {
	report := Report{}
	merged := map[string]*candidate{}
	for _, f := range files {
		if f.FileInfo().IsDir() || f.UncompressedSize64 > 250<<20 {
			continue
		}
		ext := strings.ToLower(filepath.Ext(f.Name))
		if ext != ".csv" && ext != ".json" && ext != ".jsonl" && ext != ".ndjson" {
			continue
		}
		report.Files++
		rc, err := f.Open()
		if err != nil {
			report.Warnings = append(report.Warnings, f.Name+": "+err.Error())
			continue
		}
		var records []map[string]any
		if ext == ".csv" {
			records, err = parseCSV(rc)
		} else {
			records, err = parseJSON(rc)
		}
		rc.Close()
		if err != nil {
			report.Warnings = append(report.Warnings, f.Name+": "+err.Error())
			continue
		}
		for _, raw := range records {
			c, ok := recognize(raw)
			if !ok {
				continue
			}
			report.Recognized++
			key := library.Identity(c.ASIN, c.ISBN, c.Title, c.Author)
			if old, exists := merged[key]; exists {
				merge(old, c)
			} else {
				cp := c
				merged[key] = &cp
			}
		}
	}
	now := time.Now().UTC()
	books := make([]library.Book, 0, len(merged))
	for id, c := range merged {
		status, confidence := "unread", "none"
		if explicitRead(c.Status) {
			status, confidence = "read", "explicit"
			report.Explicit++
		} else if c.Progress >= CompletionThreshold {
			status, confidence = "read", "inferred"
			report.Inferred++
		}
		if status != "read" {
			report.Unresolved++
		} else {
			report.Completed++
		}
		title := strings.TrimSpace(c.Title)
		if title == "" {
			title = c.ASIN
		}
		if title == "" {
			title = c.ISBN
		}
		books = append(books, library.Book{ID: id, ASIN: c.ASIN, ISBN: c.ISBN, Title: title, Author: c.Author, Status: status, Confidence: confidence, MaxProgress: c.Progress, ReadAt: c.ReadAt, CoverURL: c.CoverURL, FirstImported: now, LastImported: now})
	}
	if len(books) == 0 {
		report.Warnings = append(report.Warnings, "No recognizable Kindle book records were found. The export format may be new or may not contain Kindle activity.")
	}
	if err := st.UpsertBooks(ctx, books); err != nil {
		return report, err
	}
	if err := st.RecordImport(ctx, name, report.Recognized, report.Completed, strings.Join(report.Warnings, "\n")); err != nil {
		return report, err
	}
	return report, nil
}

func parseCSV(r io.Reader) ([]map[string]any, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = false
	head, err := cr.Read()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for {
		row, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		m := map[string]any{}
		for i, v := range row {
			if i < len(head) {
				m[head[i]] = v
			}
		}
		out = append(out, m)
	}
	return out, nil
}

func parseJSON(r io.Reader) ([]map[string]any, error) {
	dec := json.NewDecoder(io.LimitReader(r, 250<<20))
	dec.UseNumber()
	var out []map[string]any
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			out = append(out, x)
			for _, child := range x {
				switch child.(type) {
				case []any, map[string]any:
					walk(child)
				}
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	for {
		var root any
		if err := dec.Decode(&root); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		walk(root)
	}
	return out, nil
}

var nonAlphaNum = regexp.MustCompile(`[^a-z0-9]+`)

func normKey(s string) string { return nonAlphaNum.ReplaceAllString(strings.ToLower(s), "") }

func recognize(raw map[string]any) (candidate, bool) {
	m := map[string]string{}
	for k, v := range raw {
		m[normKey(k)] = scalar(v)
	}
	c := candidate{
		ASIN: first(m, "asin", "productasin", "contentasin", "kindleasin"), ISBN: first(m, "isbn", "isbn10", "isbn13"),
		Title: first(m, "title", "booktitle", "productname", "contenttitle", "itemname"), Author: first(m, "author", "authors", "bookauthor", "creator"),
		Status: first(m, "status", "readingstatus", "completionstatus", "readstatus", "state"), CoverURL: first(m, "coverurl", "imageurl", "thumbnailurl"),
	}
	progress := first(m, "progress", "percentread", "percentage", "readingprogress", "furthestprogress", "maxprogress", "completionpercentage", "percentcomplete")
	c.Progress = parseProgress(progress)
	date := first(m, "readat", "dateread", "completiondate", "completedat", "lastreaddate", "eventdate", "timestamp")
	c.ReadAt = parseDate(date)
	// A record is book-like only when it has an identifier or a title plus reading/order metadata.
	hasID := c.ASIN != "" || c.ISBN != ""
	hasTitle := c.Title != ""
	hasSignal := c.Progress > 0 || c.Status != "" || first(m, "digitalorderid", "orderid", "contenttype") != ""
	if !hasID && !(hasTitle && hasSignal) {
		return candidate{}, false
	}
	if !hasTitle && !hasID {
		return candidate{}, false
	}
	return c, true
}

func merge(dst *candidate, src candidate) {
	if dst.ASIN == "" {
		dst.ASIN = src.ASIN
	}
	if dst.ISBN == "" {
		dst.ISBN = src.ISBN
	}
	if src.Title != "" {
		dst.Title = src.Title
	}
	if src.Author != "" {
		dst.Author = src.Author
	}
	if src.CoverURL != "" {
		dst.CoverURL = src.CoverURL
	}
	if src.Progress > dst.Progress {
		dst.Progress = src.Progress
	}
	if explicitRead(src.Status) {
		dst.Status = src.Status
	}
	if src.ReadAt.After(dst.ReadAt) {
		dst.ReadAt = src.ReadAt
	}
}
func first(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}
func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return ""
	}
}
func parseProgress(s string) float64 {
	s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
	v, _ := strconv.ParseFloat(s, 64)
	if v > 0 && v <= 1 {
		v *= 100
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
func explicitRead(s string) bool {
	s = normKey(s)
	return s == "read" || s == "completed" || s == "complete" || s == "finished" || s == "markedasread"
}
func parseDate(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02", "01/02/2006"} {
		if t, e := time.Parse(layout, strings.TrimSpace(s)); e == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
