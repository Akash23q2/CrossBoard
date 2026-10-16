package main

import "net/http"

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func logged(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next(rec, r)
		appLogf("%s %s from %s -> %d (is_app=%q, content-type=%q, length=%d)",
			r.Method, r.URL.Path, r.RemoteAddr, rec.status,
			r.Header.Get("is_app"), r.Header.Get("Content-Type"), r.ContentLength)
	}
}
