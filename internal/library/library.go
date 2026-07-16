package library

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

type Book struct {
	ID            string    `json:"id"`
	ASIN          string    `json:"asin,omitempty"`
	ISBN          string    `json:"isbn,omitempty"`
	Title         string    `json:"title"`
	Author        string    `json:"author,omitempty"`
	Status        string    `json:"status"`
	Confidence    string    `json:"confidence"`
	MaxProgress   float64   `json:"max_progress"`
	ReadAt        time.Time `json:"read_at,omitempty"`
	CoverURL      string    `json:"cover_url,omitempty"`
	CoverPath     string    `json:"cover_path,omitempty"`
	CoverSource   string    `json:"cover_source,omitempty"`
	Excluded      bool      `json:"excluded"`
	FirstImported time.Time `json:"first_imported"`
	LastImported  time.Time `json:"last_imported"`
}

func (b Book) Displayable() bool {
	return b.Status == "read" && !b.Excluded && b.CoverPath != ""
}

func Identity(asin, isbn, title, author string) string {
	if v := normalizeID(asin); v != "" {
		return "asin:" + v
	}
	if v := normalizeID(isbn); v != "" {
		return "isbn:" + v
	}
	s := normalizeText(title) + "\x00" + normalizeText(author)
	h := sha256.Sum256([]byte(s))
	return "book:" + hex.EncodeToString(h[:12])
}

func normalizeID(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	return strings.NewReplacer("-", "", " ", "").Replace(s)
}

func normalizeText(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(s))), " ")
}
