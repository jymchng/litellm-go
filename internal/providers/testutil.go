package providers

import (
	"context"
	"encoding/json"
	"io"
	"io/ioutil"
)

func nopCloser(r io.Reader) io.ReadCloser { return ioutil.NopCloser(r) }

func nil2ctx() context.Context { return context.Background() }

func jsonUnmarshalHelper(b []byte, v any) error { return json.Unmarshal(b, v) }
