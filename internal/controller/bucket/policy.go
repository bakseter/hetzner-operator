package bucket

import (
	"fmt"
	"reflect"
)

const bucketPolicyVersion = "2012-10-17"

type BucketPolicy struct {
	Version   string            `json:"Version"`
	Statement []PolicyStatement `json:"Statement"`
}

type PolicyStatement struct {
	Sid          string              `json:"Sid"`
	Effect       string              `json:"Effect"`
	Action       string              `json:"Action"`
	Resource     []string            `json:"Resource"`
	NotPrincipal map[string][]string `json:"NotPrincipal"`
}

func newBucketPolicy(bucketName, projectID, controllerAccessKey string, allowedAccessKeys []string) *BucketPolicy {
	accessKeys := append([]string(nil), allowedAccessKeys...)
	accessKeys = append(accessKeys, controllerAccessKey)

	allowedUserARNs := make([]string, 0, len(accessKeys))
	for _, accessKey := range accessKeys {
		allowedUserARNs = append(allowedUserARNs, fmt.Sprintf("arn:aws:iam:::user/p%s:%s", projectID, accessKey))
	}

	return &BucketPolicy{
		Version: bucketPolicyVersion,
		Statement: []PolicyStatement{
			{
				Sid:    "DenyAllUsersButAllowedList",
				Effect: "Deny",
				Action: "s3:*",
				Resource: []string{
					fmt.Sprintf("arn:aws:s3:::%s", bucketName),
					fmt.Sprintf("arn:aws:s3:::%s/*", bucketName),
				},
				NotPrincipal: map[string][]string{
					"AWS": allowedUserARNs,
				},
			},
		},
	}
}

func policiesEqual(first, second *BucketPolicy) bool {
	return reflect.DeepEqual(first, second)
}
