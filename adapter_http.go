package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// httpJSONResponse is a decoded HTTP answer. Body is nil when the response
// is not a JSON object (for example an HTML login page).
type httpJSONResponse struct {
	Status   int
	Body     map[string]any
	Raw      []byte
	FinalURL string
}

// doJSONRequest performs one HTTP request with a context deadline and
// decodes a JSON object body. A transport error is returned separately so
// callers can distinguish "unreachable" from an error status.
func doJSONRequest(ctx context.Context, method, rawURL string, headers map[string]string, body []byte, timeout time.Duration) (httpJSONResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, rawURL, reader)
	if err != nil {
		return httpJSONResponse{}, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return httpJSONResponse{}, err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	out := httpJSONResponse{Status: resp.StatusCode, Raw: raw}
	if resp.Request != nil && resp.Request.URL != nil {
		out.FinalURL = resp.Request.URL.String()
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		out.Body = m
	}
	return out, nil
}
