package idempotencyservice

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"

	"idempotency-gateway/internal/domain"
)

type responseRecorder struct {
	code        int
	header      http.Header
	body        bytes.Buffer
	wroteHeader bool
}

func newResponseRecorder() *responseRecorder {
	return &responseRecorder{
		code:   http.StatusOK,
		header: make(http.Header),
	}
}

func (r *responseRecorder) Header() http.Header {
	return r.header
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	return r.body.Write(b)
}

func (r *responseRecorder) WriteHeader(code int) {
	// same behavior as http.ResponseWriter
	if r.wroteHeader {
		return
	}
	r.code = code
	r.wroteHeader = true
}

func serializeResponse(rec *responseRecorder) (domain.Response, error) {
	resp := &http.Response{
		StatusCode: rec.code,
		Header:     rec.header,
		Body:       io.NopCloser(&rec.body),
	}

	var buf bytes.Buffer
	if err := resp.Write(&buf); err != nil {
		return domain.Response{}, fmt.Errorf("serialize response: %w", err)
	}

	return domain.Response{RawData: buf.Bytes()}, nil
}

func deserializeResponse(r domain.Response, w http.ResponseWriter) error {
	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(r.RawData)), nil)
	if err != nil {
		return fmt.Errorf("deserialize response: %w", err)
	}
	defer resp.Body.Close()

	for key, values := range resp.Header {
		for _, v := range values {
			w.Header().Add(key, v)
		}
	}
	w.WriteHeader(resp.StatusCode)

	_, err = io.Copy(w, resp.Body)
	return err
}
