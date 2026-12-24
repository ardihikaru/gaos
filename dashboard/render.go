package main

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

// Templates and static assets are EMBEDDED, not copied into the image.
//
// pustaka's Dockerfile does the opposite -- it copies docs/ in -- and that is
// right for pustaka, because docs are user content, authored and validated at
// runtime. Templates and stylesheets here are program assets: they change only
// when the binary changes. Embedding makes the distroless image a single file
// and removes a COPY that could silently drift from the code that reads it.
//
//go:embed templates static
var assets embed.FS

// Renderer parses the template set. In --prod it parses once; in dev it
// reparses from disk per render, which is the same dev/prod split pustaka draws
// with its rebuild timer (main.go:455) and means a template edit needs no
// restart.
type Renderer struct {
	dev  bool
	root string // directory to read from in dev mode

	mu sync.RWMutex
	t  *template.Template
}

func NewRenderer(dev bool, root string) (*Renderer, error) {
	r := &Renderer{dev: dev, root: root}
	t, err := r.parse()
	if err != nil {
		return nil, err
	}
	r.t = t
	return r, nil
}

func (r *Renderer) parse() (*template.Template, error) {
	var src fs.FS = assets
	pattern := "templates/*.html"
	if r.dev {
		if _, err := os.Stat(r.root + "/templates"); err == nil {
			src = os.DirFS(r.root)
		}
	}
	return template.New("").Funcs(funcs).ParseFS(src, pattern)
}

func (r *Renderer) tmpl() (*template.Template, error) {
	if !r.dev {
		r.mu.RLock()
		defer r.mu.RUnlock()
		return r.t, nil
	}
	t, err := r.parse()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.t = t
	r.mu.Unlock()
	return t, nil
}

// Render writes one named template. It buffers first: a template that fails
// halfway through has already written a 200 and half a page, and the browser
// will render that half quite happily. Buffering turns a template bug into a
// 500 you can see in a log instead of a layout you cannot explain.
func (r *Renderer) Render(w http.ResponseWriter, status int, name string, data any) {
	t, err := r.tmpl()
	if err != nil {
		log.Printf("template parse: %v", err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("template %q: %v", name, err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// RenderWithChrome writes a fragment followed by the out-of-band chrome: the
// stat strip, the bell, the timeline counter, any new event pills and the
// toast. HTMX applies hx-swap-oob elements wherever they appear in the
// response, so appending them to every mutation is how five widgets stay
// current without five extra round trips.
func (r *Renderer) RenderWithChrome(w http.ResponseWriter, name string, v *View) {
	t, err := r.tmpl()
	if err != nil {
		log.Printf("template parse: %v", err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, v); err != nil {
		log.Printf("template %q: %v", name, err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	if err := t.ExecuteTemplate(&buf, "oob-chrome", v); err != nil {
		log.Printf("template oob-chrome: %v", err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}

// staticV is the embedded static files' fingerprint: the first 12 hex digits of a SHA-256 over
// every file's path and content. Every asset URL carries it as ?v= ({{asset "app.css"}}), so the
// week-long cache is busted exactly when a static file changes, and no release has to remember
// to bump a number. One value for all files, because app.js passes its own ?v= to the modules it
// imports (board.js).
var staticV = staticFingerprint(assets, "static")

func staticFingerprint(fsys fs.FS, root string) string {
	h := sha256.New()
	_ = fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", path, len(b))
		h.Write(b)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}

var funcs = template.FuncMap{
	"asset":   func(name string) string { return "static/" + name + "?v=" + staticV },
	"money":   func(v float64) string { return fmt.Sprintf("$%.2f", v) },
	"pct":     func(v float64) string { return fmt.Sprintf("%.0f%%", v) },
	"seq":     RenderSequence,
	"lines":   func(v []string) string { return strings.Join(v, "\n") },
	"join":    func(sep string, v []string) string { return strings.Join(v, sep) },
	"add":     func(a, b int) int { return a + b },
	"pluralS": pluralS,
	"num":     thousands,
	"clip":    clip,
	"confPct": func(v float64) int { return int(v*100 + 0.5) },
	// timingURL path-escapes both ids, as the answer sheet's URL does (D-081).
	"timingURL": timingURL,
	"mergeCard": func(product, card, label string) map[string]string {
		return map[string]string{"ID": card, "Label": cmp.Or(label, card), "URL": timingURL(product, card)}
	},
	// pagehref is the page address of a fragment address (D-094): what an
	// <a hx-get> carries in href, so a new tab opens a page and not a fragment.
	"pagehref": pageHref,
	// conversationURL is a card's conversation sheet (D-082).
	"conversationURL": conversationURL,
	// sendBackURL path-escapes both ids, as timingURL does (D-084).
	"sendBackURL": sendBackURL,
	// kib is a byte count in whole KiB, rounded up, for the send-back sheet.
	"kib": func(n int) int { return (n + 1023) / 1024 },
	// since is a unix time in the page's form, for a <time datetime> live.js ticks.
	"since": pageTime,
	// capResets is when the daily caps start again (D-160).
	"capResets": func() string { return capResets(autoFixNow()) },
	// styleWidth exists so a template can size a bar without the caller having
	// to build a template.CSS. It is the only func that produces CSS, and it
	// takes a number, so there is nothing to inject.
	"styleWidth": func(v float64) template.CSS { return pctStyle("width", v) },
	// ago is a unix time as the span since it ("5h"), for the first paint of a
	// <time> that live.js then keeps ticking (D-095, the table's Changed column).
	"ago": func(sec int64) string { return relSpan(time.Since(time.Unix(sec, 0))) },
	// boardFooter is a board column's last line once it is at its cap.
	"boardFooter": boardFooter,
	// chipText and chipTitle are how a label chip reads (D-103 §2.2): the
	// repository kinds in words, every other label as it is.
	"chipText":  chipText,
	"shortRepo": shortRepo,
	// repoCheckable: a placeholder or an entry that does not parse cannot be checked (a click would only spend the shared window).
	"repoCheckable": func(e string) bool { e = strings.TrimSpace(e); return repoOK(e) && !isPlaceholder(e) },
	"chipTitle":     chipTitle,
	// D-140: the words of a kind, and the id fragment of a repository's kind select.
	"kindLabel": kindWord,
	"kindID":    kindSlug,
}

// chipText is a label as its chip shows it. Only the planner-only e2e-kind
// family is reworded; the label itself, and every filter on it, is unchanged.
func chipText(label string) string {
	switch label {
	case LabelE2EKindBE:
		return "backend"
	case LabelE2EKindFullstack:
		return "frontend + backend"
	}
	return label
}

// chipTitle is the chip's tooltip: the raw label, said once, where the chip
// rewords it; "" otherwise.
func chipTitle(label string) string {
	switch label {
	case LabelE2EKindBE:
		return "Repository kind: backend only (" + label + ")"
	case LabelE2EKindFullstack:
		return "Repository kind: frontend and backend (" + label + ")"
	}
	return ""
}

// thousands writes 1284 as "1,284". The chip's count is the only caller; a
// count that can reach four digits should not be read digit by digit.
func thousands(n int) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ---------- mount-point survival ----------

// sitePrefix reads the mount point Traefik's stripPrefix announces.
//
// Lifted from pustaka/main.go:836 including its validation, and for the same
// reason: this value ends up in browser-visible output (<base href>), and an
// unproxied client can set the header to anything at all. VALIDATE, NEVER
// TRUST. The worst a forged value can then do is produce a same-site path.
//
// If the routing ever stops setting this header the dashboard's assets resolve
// against whatever owns the site root -- the landing page's 404 -- and the
// failure is silent, browser-side, and invisible to a status-code check. That
// is documented at length in deploy/traefik/dynamic.yml; it is not hypothetical.
func sitePrefix(r *http.Request) string {
	p := r.Header.Get("X-Forwarded-Prefix")
	if p == "" || len(p) > 128 {
		return ""
	}
	if p[0] != '/' || strings.HasPrefix(p, "//") {
		return ""
	}
	if strings.ContainsAny(p, "\\ \t\r\n\"'<>") || strings.Contains(p, "://") {
		return ""
	}
	for _, c := range p {
		if c < 0x20 || c == 0x7f {
			return ""
		}
	}
	return strings.TrimRight(p, "/")
}

// ---------- gzip ----------

// gzipMiddleware, lifted from pustaka/main.go:405 unchanged. The 940-line
// stylesheet on its own justifies it; the HTML fragments HTMX refetches on
// every tick justify it twice.
//
// The extension switch covers "" deliberately -- that is what "/" and every
// "/ui/*" fragment path look like, i.e. everything this service actually
// serves.
type gzWriter struct {
	http.ResponseWriter
	gz *gzip.Writer
}

func (w gzWriter) Write(b []byte) (int, error) { return w.gz.Write(b) }
func (w gzWriter) WriteHeader(code int) {
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(code)
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The live stream is never compressed. gzWriter is not an http.Flusher,
		// so wrapping it made handleStream answer 501 to every browser (they all
		// send Accept-Encoding: gzip); and a compressed stream would sit in the
		// gzip buffer instead of reaching the page. Found in M15.
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Header.Get("Range") != "" ||
			r.URL.Path == "/events/stream" || strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			next.ServeHTTP(w, r)
			return
		}
		switch strings.ToLower(path.Ext(r.URL.Path)) {
		case "", ".html", ".css", ".js", ".json", ".svg", ".txt":
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
			gz := gzip.NewWriter(w)
			defer gz.Close()
			next.ServeHTTP(gzWriter{w, gz}, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// jsonStatus writes v with an explicit status. Denials must use this: writing
// the body first commits a 200, and /healthz callers only look at the code.
func jsonStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func jsonOut(w http.ResponseWriter, v any) { jsonStatus(w, http.StatusOK, v) }
