package webapp

import (
	"context"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"kindlescreensaver/internal/importer"
	"kindlescreensaver/internal/library"
	"kindlescreensaver/internal/metadata"
	"kindlescreensaver/internal/render"
	"kindlescreensaver/internal/store"
)

type App struct {
	Store     *store.Store
	OutputDir string
	templates *template.Template
	logger    *log.Logger
}
type pageData struct {
	Books                                       []library.Book
	Total, Read, Inferred, Displayable, Missing int
	Message, Error                              string
	HasOutput                                   bool
	OutputModified                              string
}

func New(st *store.Store, output string, logger *log.Logger) (*App, error) {
	t, err := template.New("page").Funcs(template.FuncMap{"seq": func(a, b int) []int {
		v := make([]int, b-a+1)
		for i := range v {
			v[i] = a + i
		}
		return v
	}}).Parse(pageHTML)
	if err != nil {
		return nil, err
	}
	return &App{Store: st, OutputDir: output, templates: t, logger: logger}, nil
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", a.dashboard)
	mux.HandleFunc("POST /import", a.importArchive)
	mux.HandleFunc("POST /books/exclude", a.exclude)
	mux.HandleFunc("POST /resolve", a.resolve)
	mux.HandleFunc("POST /render", a.render)
	mux.HandleFunc("GET /download", a.download)
	mux.Handle("GET /mosaics/", http.StripPrefix("/mosaics/", http.FileServer(http.Dir(a.OutputDir))))
	return securityHeaders(mux)
}
func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	books, err := a.Store.Books(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	d := pageData{Books: books, Total: len(books), Message: r.URL.Query().Get("message"), Error: r.URL.Query().Get("error")}
	for _, b := range books {
		if b.Status == "read" {
			d.Read++
		}
		if b.Confidence == "inferred" {
			d.Inferred++
		}
		if b.Displayable() {
			d.Displayable++
		}
		if b.Status == "read" && !b.Excluded && b.CoverPath == "" {
			d.Missing++
		}
	}
	if fi, e := os.Stat(filepath.Join(a.OutputDir, "kindle-wall-01.jpg")); e == nil {
		d.HasOutput = true
		d.OutputModified = fi.ModTime().Format("Jan 2, 2006 3:04 PM")
	}
	if err := a.templates.Execute(w, d); err != nil {
		a.logger.Print(err)
	}
}
func (a *App) importArchive(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 300<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		a.redirectErr(w, r, "Upload is invalid or exceeds 300 MB")
		return
	}
	f, h, err := r.FormFile("export")
	if err != nil {
		a.redirectErr(w, r, "Choose an Amazon export ZIP")
		return
	}
	defer f.Close()
	size, err := f.Seek(0, 2)
	if err != nil {
		a.redirectErr(w, r, err.Error())
		return
	}
	f.Seek(0, 0)
	report, err := importer.ImportReader(r.Context(), a.Store, h.Filename, f, size)
	if err != nil {
		a.redirectErr(w, r, err.Error())
		return
	}
	covers, _ := metadata.New().ResolveAll(r.Context(), a.Store)
	msg := fmt.Sprintf("Imported %d completed books (%d explicit, %d inferred); resolved %d new covers", report.Completed, report.Explicit, report.Inferred, covers.Resolved)
	if len(report.Warnings) > 0 {
		msg += ". " + strings.Join(report.Warnings, "; ")
	}
	a.redirectOK(w, r, msg)
}
func (a *App) exclude(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		a.redirectErr(w, r, err.Error())
		return
	}
	excluded, _ := strconv.ParseBool(r.FormValue("excluded"))
	if err := a.Store.SetExcluded(r.Context(), r.FormValue("id"), excluded); err != nil {
		a.redirectErr(w, r, err.Error())
		return
	}
	a.redirectOK(w, r, "Book display preference updated")
}
func (a *App) resolve(w http.ResponseWriter, r *http.Request) {
	report, err := metadata.New().ResolveAll(r.Context(), a.Store)
	if err != nil {
		a.redirectErr(w, r, err.Error())
		return
	}
	a.redirectOK(w, r, fmt.Sprintf("Cover lookup complete: %d resolved, %d cached, %d still missing", report.Resolved, report.Cached, report.Missing))
}
func (a *App) render(w http.ResponseWriter, r *http.Request) {
	result, err := render.Generate(r.Context(), a.Store, a.OutputDir, 0)
	if err != nil {
		a.redirectErr(w, r, err.Error())
		return
	}
	a.redirectOK(w, r, fmt.Sprintf("Generated %d HD mosaics from %d books", result.Images, result.Books))
}
func (a *App) download(w http.ResponseWriter, r *http.Request) {
	path := a.OutputDir + ".zip"
	if _, err := os.Stat(path); err != nil {
		http.Error(w, "Render the mosaics first", 404)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="kindle-wall-hd.zip"`)
	http.ServeFile(w, r, path)
}
func (a *App) redirectOK(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/?message="+urlQuery(msg), http.StatusSeeOther)
}
func (a *App) redirectErr(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/?error="+urlQuery(msg), http.StatusSeeOther)
}
func urlQuery(s string) string { return url.QueryEscape(s) }
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; img-src 'self' data:")
		next.ServeHTTP(w, r)
	})
}

func Serve(ctx context.Context, addr string, a *App) error {
	srv := &http.Server{Addr: addr, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	a.logger.Printf("Kindle Wall is available at http://%s", addr)
	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

const pageHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Kindle Wall</title><style>
:root{color-scheme:dark;--bg:#11100e;--panel:#1d1b17;--ink:#f4eee2;--muted:#aaa294;--gold:#e3ae57;--red:#f08b7d}*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:16px/1.45 system-ui,sans-serif}main{max-width:1100px;margin:auto;padding:38px 24px}h1{font:700 42px Georgia,serif;margin:0}.lede{color:var(--muted);margin:4px 0 28px}.grid{display:grid;grid-template-columns:repeat(5,1fr);gap:12px}.stat,.panel{background:var(--panel);border:1px solid #322f29;border-radius:12px;padding:18px}.stat b{font-size:28px;display:block;color:var(--gold)}.panel{margin-top:18px}.steps{display:grid;grid-template-columns:1fr 1fr 1fr;gap:18px}.step h2{font-size:18px;margin-top:0}.button,button{display:inline-block;border:0;border-radius:7px;background:var(--gold);color:#21180c;font-weight:700;padding:10px 15px;text-decoration:none;cursor:pointer}input[type=file]{width:100%;margin:8px 0 14px;color:var(--muted)}.notice{padding:12px 15px;border-radius:8px;margin:15px 0;background:#263625}.error{background:#482723;color:#ffd8d1}.books{width:100%;border-collapse:collapse}.books th,.books td{text-align:left;padding:10px;border-bottom:1px solid #34312b}.books th{color:var(--muted);font-size:13px}.tag{font-size:12px;padding:3px 7px;border-radius:20px;background:#38342d}.missing{color:var(--red)}.preview{display:grid;grid-template-columns:repeat(4,1fr);gap:8px;margin-top:14px}.preview img{width:100%;aspect-ratio:16/9;object-fit:cover;background:#000}@media(max-width:750px){.grid{grid-template-columns:repeat(2,1fr)}.steps{grid-template-columns:1fr}.preview{grid-template-columns:repeat(2,1fr)}}
</style></head><body><main><h1>Kindle Wall</h1><p class="lede">Your finished books, arranged for the Fire TV photo screensaver.</p>{{if .Message}}<div class="notice">{{.Message}}</div>{{end}}{{if .Error}}<div class="notice error">{{.Error}}</div>{{end}}
<section class="grid"><div class="stat"><b>{{.Total}}</b>library</div><div class="stat"><b>{{.Read}}</b>read</div><div class="stat"><b>{{.Inferred}}</b>inferred</div><div class="stat"><b>{{.Displayable}}</b>with covers</div><div class="stat"><b>{{.Missing}}</b>missing art</div></section>
<section class="panel steps"><div class="step"><h2>1. Import Amazon data</h2><p>On Amazon's <a href="https://www.amazon.com/hz/privacy-central/data-requests/preview.html">Request My Data</a> page, choose <strong>Kindle</strong>, submit and confirm the request, then download the ZIP when Amazon emails you. Upload that ZIP here without unzipping it.</p><form method="post" action="/import" enctype="multipart/form-data"><input type="file" name="export" accept=".zip,application/zip" required><button>Import and find covers</button></form></div><div class="step"><h2>2. Generate mosaics</h2><p>Creates twelve balanced 1920×1080 JPEGs.</p><form method="post" action="/render"><button>Generate 12 mosaics</button></form></div><div class="step"><h2>3. Set the Fire TV screensaver</h2>{{if .HasOutput}}<p>Generated {{.OutputModified}}.</p><a class="button" href="/download">Download ZIP</a>{{else}}<p>Generate the set before downloading it.</p>{{end}}<ol><li>Extract the downloaded ZIP.</li><li>Using the same Amazon account as the Fire TV, create a <strong>Kindle Wall</strong> album in <a href="https://www.amazon.com/photos">Amazon Photos</a>. Remove its old images and upload the twelve new JPEGs.</li><li>On Fire TV, choose the album under <strong>Settings → Display &amp; Sounds → Screen Saver → Current Screensaver</strong>.</li><li>For Ambient Experience, use <strong>Settings → Display &amp; Sounds → Ambient Experience → Ambient Preferences → Change Background</strong> and choose the album from personal photos.</li></ol></div></section>
{{if .HasOutput}}<section class="panel"><h2>Preview</h2><div class="preview">{{range $i := (seq 1 12)}}<img loading="lazy" src="/mosaics/kindle-wall-{{printf "%02d" $i}}.jpg">{{end}}</div></section>{{end}}
<section class="panel"><h2>Completed books</h2><p class="lede">Inferred means Amazon reported at least 95% progress. Excluded or unresolved books do not appear in mosaics.</p><div style="overflow:auto"><table class="books"><thead><tr><th>Title</th><th>Author</th><th>Evidence</th><th>Progress</th><th>Cover</th><th>Display</th></tr></thead><tbody>{{if eq .Read 0}}<tr><td colspan="6">No completed books imported yet.</td></tr>{{end}}{{range .Books}}{{if eq .Status "read"}}<tr><td>{{.Title}}</td><td>{{.Author}}</td><td><span class="tag">{{.Confidence}}</span></td><td>{{printf "%.0f%%" .MaxProgress}}</td><td>{{if .CoverPath}}ready{{else}}<span class="missing">missing</span>{{end}}</td><td><form method="post" action="/books/exclude"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="excluded" value="{{if .Excluded}}false{{else}}true{{end}}"><button>{{if .Excluded}}Include{{else}}Exclude{{end}}</button></form></td></tr>{{end}}{{end}}</tbody></table></div></section>
</main></body></html>`
