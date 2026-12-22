package api

import (
	"bytes"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/gofiber/adaptor/v2"
	"github.com/gofiber/fiber/v2"
)

// adaptorHTTPHandler wraps a net/http handler for Fiber (used for /metrics).
func adaptorHTTPHandler(h http.Handler) fiber.Handler {
	return adaptor.HTTPHandler(h)
}

// fmtSscanf parses an integer query param value.
func fmtSscanf(v string, out *int) (int, error) {
	n := 0
	ok := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c < '0' || c > '9' {
			return 0, scanErr("invalid integer")
		}
		n = n*10 + int(c-'0')
		ok = true
	}
	if !ok {
		return 0, scanErr("invalid integer")
	}
	*out = n
	return n, nil
}

type scanErr string

func (e scanErr) Error() string { return string(e) }

// multipartModelField scans a multipart body for the "model" form field.
func multipartModelField(contentType string, body []byte) (string, error) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", err
	}
	boundary, ok := params["boundary"]
	if !ok {
		return "", scanErr("missing multipart boundary")
	}
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	form, err := reader.ReadForm(64 << 20)
	if err != nil {
		return "", err
	}
	defer func() { _ = form.RemoveAll() }()
	if v := form.Value["model"]; len(v) > 0 {
		return v[0], nil
	}
	return "", nil
}
