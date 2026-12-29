package s3

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBucketLifecycle(t *testing.T) {
	bucketExists := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=access/") {
			t.Errorf("request is not signed with the supplied access key")
		}
		if !strings.Contains(r.Header.Get("Authorization"), "/fsn1/s3/aws4_request") {
			t.Errorf("request does not use the fsn1 signing region: %s", r.Header.Get("Authorization"))
		}
		if r.URL.Path != "/pg-backups" && r.URL.Path != "/pg-backups/" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		switch r.Method {
		case http.MethodHead:
			if bucketExists {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		case http.MethodPut:
			bucketExists = true
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			if !bucketExists {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`<Error><Code>NoSuchBucket</Code><Message>missing</Message></Error>`))
				return
			}
			bucketExists = false
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	ctx := context.Background()
	exists, _, err := client.BucketExists(ctx, "pg-backups", "fsn1")
	if err != nil || exists {
		t.Fatalf("expected missing bucket, exists=%v err=%v", exists, err)
	}
	if err := client.CreateBucket(ctx, "pg-backups", "fsn1"); err != nil {
		t.Fatal(err)
	}
	exists, location, err := client.BucketExists(ctx, "pg-backups", "fsn1")
	if err != nil || !exists || location != "fsn1" {
		t.Fatalf("expected existing fsn1 bucket, exists=%v location=%q err=%v", exists, location, err)
	}
	if err := client.DeleteBucket(ctx, "pg-backups", "fsn1"); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteBucket(ctx, "pg-backups", "fsn1"); err != nil {
		t.Fatalf("expected repeated delete to be idempotent: %v", err)
	}
}

func TestBucketExistsDetectsDifferentRegion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-amz-bucket-region", "nbg1")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>AuthorizationHeaderMalformed</Code><Message>wrong region</Message><Region>nbg1</Region></Error>`))
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	exists, location, err := client.BucketExists(context.Background(), "pg-backups", "fsn1")
	if err != nil {
		t.Fatal(err)
	}
	if !exists || location != "nbg1" {
		t.Fatalf("expected nbg1 bucket, exists=%v location=%q", exists, location)
	}
}

func TestDeleteBucketIgnoresNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchBucket</Code><Message>missing</Message></Error>`))
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	if err := client.DeleteBucket(context.Background(), "pg-backups", "fsn1"); err != nil {
		t.Fatal(err)
	}
}

func TestCreateBucketSendsLocation(t *testing.T) {
	var requestBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("unexpected method %s", r.Method)
		}
		decoder := xml.NewDecoder(r.Body)
		for {
			token, err := decoder.Token()
			if err != nil {
				break
			}
			if element, ok := token.(xml.StartElement); ok && element.Name.Local == "LocationConstraint" {
				var location string
				if err := decoder.DecodeElement(&location, &element); err != nil {
					t.Error(err)
				}
				requestBody = location
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	if err := client.CreateBucket(context.Background(), "pg-backups", "fsn1"); err != nil {
		t.Fatal(err)
	}
	if requestBody != "fsn1" {
		t.Fatalf("expected location constraint fsn1, got %q", requestBody)
	}
}

func newTestClient(t *testing.T, serverURL, location string) *MinioClient {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := newClient(fmt.Sprintf("%s:%s", parsed.Hostname(), parsed.Port()), location, Credentials{
		AccessKey: "access",
		SecretKey: "secret",
	}, false, http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	return client
}
