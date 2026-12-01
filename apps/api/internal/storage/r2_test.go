package storage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestS3PutSupportsUnseekableObjectStream(t *testing.T) {
	var data []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || r.URL.Path != "/bucket/object.png" {
			t.Error("unexpected request")
		}
		data, _ = io.ReadAll(r.Body)
		w.Header().Set("ETag", `"test"`)
		w.WriteHeader(200)
	}))
	defer server.Close()
	driver, err := NewS3DriverFromProfile(context.Background(), "target", server.URL, "us-east-1", "bucket", "access", "secret", "")
	if err != nil {
		t.Fatal(err)
	}
	source := io.NopCloser(strings.NewReader("source object bytes"))
	if err := driver.Put(context.Background(), "object.png", source, 19, "image/png"); err != nil {
		t.Fatal(err)
	}
	if string(data) != "source object bytes" {
		t.Fatalf("body corrupted: %q", data)
	}
	if err := driver.Put(context.Background(), "object.png", io.NopCloser(strings.NewReader("short")), 19, "image/png"); err == nil {
		t.Fatal("truncated stream accepted")
	}
}
