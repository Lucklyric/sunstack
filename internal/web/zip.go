package web

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"sync"
)

// zipped sends the answers of the API in about a tenth of their size: a phone
// away from home gets a whole state at each change. A terminal is no plain
// answer, and asset packs each file once.
func zipped(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/terminal" || !takesZip(r) {
			next.ServeHTTP(w, r)
			return
		}
		z := &zipWriter{ResponseWriter: w}
		defer z.close()
		next.ServeHTTP(z, r)
	})
}

func takesZip(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
}

var zips = sync.Pool{New: func() any { z, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed); return z }}

type zipWriter struct {
	http.ResponseWriter
	to *gzip.Writer // set with the header
}

func (z *zipWriter) WriteHeader(code int) {
	if z.to == nil {
		z.Header().Set("Content-Encoding", "gzip")
		z.Header().Add("Vary", "Accept-Encoding")
		z.to = zips.Get().(*gzip.Writer)
		z.to.Reset(z.ResponseWriter)
	}
	z.ResponseWriter.WriteHeader(code)
}

func (z *zipWriter) Write(b []byte) (int, error) {
	if z.to == nil {
		z.WriteHeader(http.StatusOK)
	}
	return z.to.Write(b)
}

func (z *zipWriter) close() {
	if z.to != nil {
		_ = z.to.Close()
		zips.Put(z.to)
	}
}

// FlushError is what an http.ResponseController calls: a stream sends each
// event at once.
func (z *zipWriter) FlushError() error {
	if z.to != nil {
		if err := z.to.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(z.ResponseWriter).Flush()
}

var zippedFiles sync.Map // name -> its bytes, packed

func zippedFile(name string, b []byte) []byte {
	if z, ok := zippedFiles.Load(name); ok {
		return z.([]byte)
	}
	var out bytes.Buffer
	z, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	_, _ = z.Write(b)
	_ = z.Close()
	zippedFiles.Store(name, out.Bytes())
	return out.Bytes()
}
