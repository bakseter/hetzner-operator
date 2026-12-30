package bucket

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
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
	exists, _, err := client.bucketExists(ctx, "pg-backups", "fsn1")
	if err != nil || exists {
		t.Fatalf("expected missing bucket, exists=%v err=%v", exists, err)
	}
	if err := client.createBucket(ctx, "pg-backups", "fsn1"); err != nil {
		t.Fatal(err)
	}
	exists, location, err := client.bucketExists(ctx, "pg-backups", "fsn1")
	if err != nil || !exists || location != "fsn1" {
		t.Fatalf("expected existing fsn1 bucket, exists=%v location=%q err=%v", exists, location, err)
	}
	if err := client.deleteBucket(ctx, "pg-backups", "fsn1"); err != nil {
		t.Fatal(err)
	}
	if err := client.deleteBucket(ctx, "pg-backups", "fsn1"); err != nil {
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
	exists, location, err := client.bucketExists(context.Background(), "pg-backups", "fsn1")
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
	if err := client.deleteBucket(context.Background(), "pg-backups", "fsn1"); err != nil {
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
	if err := client.createBucket(context.Background(), "pg-backups", "fsn1"); err != nil {
		t.Fatal(err)
	}
	if requestBody != "fsn1" {
		t.Fatalf("expected location constraint fsn1, got %q", requestBody)
	}
}

func TestGetBucketPolicyReturnsNilWhenAbsent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<Error><Code>NoSuchBucketPolicy</Code><Message>missing policy</Message></Error>`))
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	policy, err := client.getBucketPolicy(context.Background(), "pg-backups")
	if err != nil {
		t.Fatal(err)
	}
	if policy != nil {
		t.Fatalf("expected absent policy to be nil, got %#v", policy)
	}
}

func TestGetBucketPolicyPropagatesMissingBucket(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<Error><Code>NoSuchBucket</Code><Message>missing bucket</Message></Error>`))
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	if _, err := client.getBucketPolicy(context.Background(), "pg-backups"); err == nil {
		t.Fatal("expected NoSuchBucket error")
	}
}

func TestGetBucketPolicyReadsJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"Version":"2012-10-17",
			"Statement":[{
				"Sid":"DenyAllUsersButAllowedList",
				"Effect":"Deny",
				"Action":"s3:*",
				"Resource":["arn:aws:s3:::pg-backups","arn:aws:s3:::pg-backups/*"],
				"NotPrincipal":{"AWS":["arn:aws:iam:::user/p1234567:KEY"]}
			}]
		}`))
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	policy, err := client.getBucketPolicy(context.Background(), "pg-backups")
	if err != nil {
		t.Fatal(err)
	}
	if policy == nil || len(policy.Statement) != 1 || policy.Statement[0].Sid != "DenyAllUsersButAllowedList" {
		t.Fatalf("unexpected policy: %#v", policy)
	}
}

func TestSetBucketPolicyDeletesWhenNoStatementsRemain(t *testing.T) {
	var method string
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		contents, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		body = string(contents)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	if err := client.setBucketPolicy(context.Background(), "pg-backups", BucketPolicy{Version: bucketPolicyVersion}); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodDelete {
		t.Fatalf("expected DELETE for empty policy, got %s", method)
	}
	if body != "" {
		t.Fatalf("expected empty DELETE body, got %q", body)
	}
}

func TestSetBucketPolicyWritesJSON(t *testing.T) {
	var method string
	var policy BucketPolicy
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		if err := json.NewDecoder(r.Body).Decode(&policy); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "fsn1")
	desired := newBucketPolicy("pg-backups", "1234567", "CONTROLLER", nil)
	if err := client.setBucketPolicy(context.Background(), "pg-backups", *desired); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPut {
		t.Fatalf("expected PUT for policy, got %s", method)
	}
	if len(policy.Statement) != 1 {
		t.Fatalf("expected one statement in request, got %#v", policy)
	}
}

func newTestClient(t *testing.T, serverURL, location string) *MinioClient {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := newClient(fmt.Sprintf("%s:%s", parsed.Hostname(), parsed.Port()), location, S3Credentials{
		AccessKey: "access",
		SecretKey: "secret",
	}, false, http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	return client
}
