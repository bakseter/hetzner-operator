package s3

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type Credentials struct {
	AccessKey string
	SecretKey string
}

type Client interface {
	BucketExists(ctx context.Context, name, location string) (bool, string, error)
	CreateBucket(ctx context.Context, name, location string) error
	DeleteBucket(ctx context.Context, name, location string) error
}

type MinioClient struct {
	client *minio.Client
}

func New(endpoint, location string, creds Credentials) (*MinioClient, error) {
	return newClient(endpoint, location, creds, true, nil)
}

func newClient(endpoint, location string, creds Credentials, secure bool, transport http.RoundTripper) (*MinioClient, error) {
	client, err := minio.New(endpoint, &minio.Options{
		Creds:        credentials.NewStaticV4(creds.AccessKey, creds.SecretKey, ""),
		Secure:       secure,
		Transport:    transport,
		Region:       location,
		BucketLookup: minio.BucketLookupPath,
		MaxRetries:   2,
	})
	if err != nil {
		return nil, fmt.Errorf("create S3 client: %w", err)
	}
	return &MinioClient{client: client}, nil
}

func (c *MinioClient) BucketExists(ctx context.Context, name, location string) (bool, string, error) {
	exists, err := c.client.BucketExists(ctx, name)
	if err != nil {
		response := minio.ToErrorResponse(err)
		if response.Region != "" && response.Region != location {
			return true, response.Region, nil
		}
		return false, "", err
	}
	if !exists {
		return false, "", nil
	}
	return true, location, nil
}

func (c *MinioClient) CreateBucket(ctx context.Context, name, location string) error {
	return c.client.MakeBucket(ctx, name, minio.MakeBucketOptions{Region: location})
}

func (c *MinioClient) DeleteBucket(ctx context.Context, name, location string) error {
	err := c.client.RemoveBucket(ctx, name)
	var response minio.ErrorResponse
	if errors.As(err, &response) && response.StatusCode == http.StatusNotFound {
		return nil
	}
	return err
}
