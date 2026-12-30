package bucket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type S3Credentials struct {
	AccessKey string
	SecretKey string
}

type S3Client interface {
	bucketExists(ctx context.Context, name, location string) (bool, string, error)
	createBucket(ctx context.Context, name, location string) error
	deleteBucket(ctx context.Context, name, location string) error
	setBucketPolicy(ctx context.Context, name string, policy BucketPolicy) error
	getBucketPolicy(ctx context.Context, name string) (*BucketPolicy, error)
}

type MinioClient struct {
	client *minio.Client
}

func NewS3Client(endpoint, location string, creds S3Credentials) (*MinioClient, error) {
	return newClient(endpoint, location, creds, true, nil)
}

func newClient(endpoint, location string, creds S3Credentials, secure bool, transport http.RoundTripper) (*MinioClient, error) {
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

func (c *MinioClient) bucketExists(ctx context.Context, name, location string) (bool, string, error) {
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

func (c *MinioClient) createBucket(ctx context.Context, name, location string) error {
	return c.client.MakeBucket(ctx, name, minio.MakeBucketOptions{Region: location})
}

func (c *MinioClient) deleteBucket(ctx context.Context, name, location string) error {
	err := c.client.RemoveBucket(ctx, name)

	var response minio.ErrorResponse
	if errors.As(err, &response) && response.StatusCode == http.StatusNotFound {
		return nil
	}
	return err
}

func (c *MinioClient) setBucketPolicy(ctx context.Context, name string, policy BucketPolicy) error {
	if len(policy.Statement) == 0 {
		return c.client.SetBucketPolicy(ctx, name, "")
	}

	policyBytes, err := json.Marshal(policy)
	if err != nil {
		return fmt.Errorf("marshal bucket policy: %w", err)
	}
	return c.client.SetBucketPolicy(ctx, name, string(policyBytes))
}

func (c *MinioClient) getBucketPolicy(ctx context.Context, name string) (*BucketPolicy, error) {
	policy, err := c.client.GetBucketPolicy(ctx, name)
	if err != nil {
		// Minio maps NoSuchBucketPolicy to ("", nil). Other errors,
		// including NoSuchBucket, must not be mistaken for an absent policy.
		return nil, err
	}

	if policy == "" {
		return nil, nil
	}

	var bucketPolicy BucketPolicy
	if err := json.Unmarshal([]byte(policy), &bucketPolicy); err != nil {
		return nil, fmt.Errorf("failed to unmarshal bucket policy: %w", err)
	}

	return &bucketPolicy, nil
}
