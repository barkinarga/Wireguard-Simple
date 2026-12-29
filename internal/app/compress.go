package app

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

type asset struct {
	contentType, etag string
	plain, gzipped    []byte
}

// loadAssets compresses the embedded interface once at startup. Browsers keep
// a copy and only confirm that it is current, so updates apply immediately.
func loadAssets(files fs.FS) (map[string]asset, error) {
	assets := map[string]asset{}
	names, err := fs.Glob(files, "*")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		contentType := mime.TypeByExtension(path.Ext(name))
		switch path.Ext(name) {
		case ".html":
			contentType = "text/html; charset=utf-8"
		case ".js":
			contentType = "text/javascript; charset=utf-8"
		case ".css":
			contentType = "text/css; charset=utf-8"
		case ".svg":
			contentType = "image/svg+xml"
		default:
			continue
		}
		plain, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		var packed bytes.Buffer
		writer, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
		_, _ = writer.Write(plain)
		_ = writer.Close()
		digest := sha256.Sum256(plain)
		assets["/"+name] = asset{contentType: contentType, etag: `W/"` + hex.EncodeToString(digest[:12]) + `"`, plain: plain, gzipped: packed.Bytes()}
	}
	if index, ok := assets["/index.html"]; ok {
		assets["/"] = index
	}
	return assets, nil
}
func (s *HTTPServer) static(w http.ResponseWriter, r *http.Request) {
	file, ok := s.assets[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", file.contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Vary", "Accept-Encoding")
	w.Header().Set("ETag", file.etag)
	body := file.plain
	if acceptsGzip(r) {
		w.Header().Set("Content-Encoding", "gzip")
		body = file.gzipped
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

func acceptsGzip(r *http.Request) bool {
	for _, item := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, quality, _ := strings.Cut(strings.TrimSpace(item), ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") {
			return strings.Trim(strings.TrimPrefix(strings.ReplaceAll(quality, " ", ""), "q="), "0.") != "" || quality == ""
		}
	}
	return false
}

var gzipWriters = sync.Pool{New: func() any {
	writer, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
	return writer
}}

// compressedJSON is for monitoring data only. Responses with tokens or keys
// are never compressed.
func compressedJSON(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		apiError(w, 500, "Could not prepare response")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Vary", "Accept-Encoding")
	if len(body) < 1024 || !acceptsGzip(r) {
		_, _ = w.Write(body)
		return
	}
	w.Header().Set("Content-Encoding", "gzip")
	writer := gzipWriters.Get().(*gzip.Writer)
	defer gzipWriters.Put(writer)
	writer.Reset(w)
	_, _ = writer.Write(body)
	_ = writer.Close()
}
