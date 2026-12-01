package web

import (
	"bufio"
	"compress/gzip"
	"errors"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// minGzipSize is the smallest body worth compressing: below about a kilobyte
// the gzip header and the CPU cost outweigh what is saved.
const minGzipSize = 1024

// compressible reports whether a Content-Type is text that gzip shrinks.
// Images, PDFs and archives (receipts) are compressed already.
func compressible(ctype string) bool {
	mt, _, err := mime.ParseMediaType(ctype)
	if err != nil {
		return false
	}
	switch {
	case strings.HasPrefix(mt, "text/"):
		return true
	case mt == "application/json", mt == "application/javascript", mt == "application/xml",
		mt == "image/svg+xml", strings.HasSuffix(mt, "+json"), strings.HasSuffix(mt, "+xml"):
		return true
	}
	return false
}

// AcceptsGzip reports whether the request's Accept-Encoding allows gzip.
func AcceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		if coding != "gzip" && coding != "*" {
			continue
		}
		q := 1.0
		for _, p := range strings.Split(params, ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = f
				}
			}
		}
		return q > 0
	}
	return false
}

var gzipPool = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(nil, gzip.DefaultCompression)
	return zw
}}

// Gzip compresses next's responses for clients that accept it, when they
// are text (JSON and the like; see compressible) of at least minGzipSize
// bytes and not already encoded. A response is held back until its first
// kilobyte is written (or the handler flushes or returns) to decide. HEAD
// requests, range requests and responses without a body (204, 304) pass
// through untouched, as do binary files such as receipt images and PDFs.
// It works under HTTP/1.1 and HTTP/2 and can sit inside or outside other
// middleware (authentication...): it only wraps the ResponseWriter, which it
// lets http.ResponseController reach through Unwrap.
func Gzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.Header.Get("Range") != "" || !AcceptsGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipWriter{w: w}
		defer gw.close()
		next.ServeHTTP(gw, r)
	})
}

type gzipWriter struct {
	w       http.ResponseWriter
	code    int    // status passed to WriteHeader, 0 = not yet
	buf     []byte // body held back until the decision
	decided bool
	zw      *gzip.Writer // nil: passing through
	failed  error
}

func (g *gzipWriter) Header() http.Header { return g.w.Header() }

// Unwrap lets http.ResponseController reach the real writer (deadlines...).
func (g *gzipWriter) Unwrap() http.ResponseWriter { return g.w }

func (g *gzipWriter) WriteHeader(code int) {
	if g.code != 0 || g.decided {
		return
	}
	if code >= 100 && code < 200 {
		g.w.WriteHeader(code) // informational: not the final status
		return
	}
	g.code = code
	// Nothing to compress: send the status at once.
	if code == http.StatusNoContent || code == http.StatusNotModified {
		g.decide(false)
	}
}

func (g *gzipWriter) Write(p []byte) (int, error) {
	if g.code == 0 {
		g.WriteHeader(http.StatusOK)
	}
	if !g.decided {
		g.buf = append(g.buf, p...)
		if len(g.buf) < minGzipSize {
			// A declared length below the threshold settles it now.
			if n, err := strconv.Atoi(g.Header().Get("Content-Length")); err == nil && n < minGzipSize {
				return len(p), g.decide(false)
			}
			return len(p), nil
		}
		return len(p), g.decide(g.wanted())
	}
	if g.zw != nil {
		return g.zw.Write(p)
	}
	return g.w.Write(p)
}

// wanted reports whether this response should be compressed, given what the
// handler has said about it.
func (g *gzipWriter) wanted() bool {
	h := g.Header()
	if h.Get("Content-Encoding") != "" || g.code == http.StatusNoContent || g.code == http.StatusNotModified || g.code == http.StatusPartialContent {
		return false
	}
	ctype := h.Get("Content-Type")
	if ctype == "" {
		ctype = http.DetectContentType(g.buf)
	}
	return compressible(ctype)
}

// decide sends the status and whatever was held back, compressed or not.
func (g *gzipWriter) decide(compress bool) error {
	if g.decided {
		return g.failed
	}
	g.decided = true
	h := g.Header()
	if g.code == 0 {
		g.code = http.StatusOK
	}
	if g.code != http.StatusNoContent && g.code != http.StatusNotModified && compressible(h.Get("Content-Type")) {
		h.Add("Vary", "Accept-Encoding")
	}
	if compress {
		h.Del("Content-Length")
		h.Set("Content-Encoding", "gzip")
		// A strong validator names the uncompressed bytes; mark ours weak.
		if et := h.Get("ETag"); et != "" && !strings.HasPrefix(et, "W/") {
			h.Set("ETag", "W/"+et)
		}
		g.zw = gzipPool.Get().(*gzip.Writer)
		g.zw.Reset(g.w)
	}
	g.w.WriteHeader(g.code)
	if len(g.buf) > 0 {
		var err error
		if g.zw != nil {
			_, err = g.zw.Write(g.buf)
		} else {
			_, err = g.w.Write(g.buf)
		}
		g.buf = nil
		g.failed = err
	}
	return g.failed
}

// Flush sends what has been written so far: a streaming handler is not held
// back waiting for a kilobyte.
func (g *gzipWriter) Flush() {
	if !g.decided {
		if g.code == 0 && len(g.buf) == 0 {
			return
		}
		g.decide(len(g.buf) > 0 && g.wanted())
	}
	if g.zw != nil {
		g.zw.Flush()
	}
	if f, ok := g.w.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack passes through for protocols that take over the connection.
func (g *gzipWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := g.w.(http.Hijacker); ok && !g.decided {
		return h.Hijack()
	}
	return nil, nil, errors.New("gzip: cannot hijack this response")
}

func (g *gzipWriter) close() {
	if !g.decided {
		if g.code == 0 && len(g.buf) == 0 {
			return // the handler wrote nothing; net/http sends its own 200
		}
		g.decide(len(g.buf) >= minGzipSize && g.wanted())
	}
	if g.zw != nil {
		g.zw.Close()
		g.zw.Reset(nil)
		gzipPool.Put(g.zw)
		g.zw = nil
	}
}
