package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"testing"

	"kindlescreensaver/internal/store"
)

func TestImportCompletionAndMerge(t *testing.T) {
	t.Parallel()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("Digital Orders.csv")
	w.Write([]byte("ASIN,Title,Author,Status\nA1,Explicit Book,Ada,completed\nA2,Inferred Book,Ben,\nA3,Started Book,Cam,\n"))
	w, _ = zw.Create("Kindle/Activity.json")
	w.Write([]byte(`{"payload":{"records":[{"asin":"A2","percentRead":0.95,"eventDate":"2026-01-02T03:04:05Z"},{"asin":"A3","percentage":"94%"}]}}`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := ImportReader(context.Background(), st, "export.zip", bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if report.Completed != 2 || report.Explicit != 1 || report.Inferred != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	books, err := st.Books(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 3 {
		t.Fatalf("got %d books, want 3", len(books))
	}
	byASIN := map[string]string{}
	progress := map[string]float64{}
	for _, b := range books {
		byASIN[b.ASIN] = b.Status
		progress[b.ASIN] = b.MaxProgress
	}
	if byASIN["A1"] != "read" || byASIN["A2"] != "read" || byASIN["A3"] != "unread" {
		t.Fatalf("unexpected statuses: %#v", byASIN)
	}
	if progress["A2"] != 95 {
		t.Fatalf("fractional progress was not normalized: %v", progress["A2"])
	}
}

func TestParseJSONLinesAndNestedObjects(t *testing.T) {
	records, err := parseJSON(bytes.NewBufferString("{\"wrapper\":{\"asin\":\"A1\",\"title\":\"One\",\"status\":\"read\"}}\n{\"asin\":\"A2\",\"title\":\"Two\",\"percentRead\":96}\n"))
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, r := range records {
		if _, ok := recognize(r); ok {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("got %d recognized records, want 2", found)
	}
}
