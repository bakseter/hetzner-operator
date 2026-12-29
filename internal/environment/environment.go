package environment

import (
	"fmt"
	"os"
)

type Environment struct {
	S3AccessKey string
	S3SecretKey string
}

func NewEnvironment() (*Environment, error) {
	accessKey := os.Getenv("HETZNER_S3_ACCESS_KEY")
	if accessKey == "" {
		return nil, fmt.Errorf("environment variable HETZNER_S3_ACCESS_KEY is required")
	}

	secretKey := os.Getenv("HETZNER_S3_SECRET_KEY")
	if secretKey == "" {
		return nil, fmt.Errorf("environment variable HETZNER_S3_SECRET_KEY is required")
	}

	return &Environment{
		S3AccessKey: accessKey,
		S3SecretKey: secretKey,
	}, nil
}
