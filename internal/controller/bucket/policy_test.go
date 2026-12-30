package bucket

import (
	"reflect"
	"testing"
)

func TestNewBucketPolicy(t *testing.T) {
	allowedKeys := []string{"ALLOWED"}
	policy := newBucketPolicy("pg-backups", "1234567", "CONTROLLER", allowedKeys)

	if policy.Version != bucketPolicyVersion || len(policy.Statement) != 1 {
		t.Fatalf("unexpected policy: %#v", policy)
	}
	statement := policy.Statement[0]
	if statement.Sid != "DenyAllUsersButAllowedList" || statement.Effect != "Deny" || statement.Action != "s3:*" {
		t.Fatalf("unexpected statement: %#v", statement)
	}
	expectedResources := []string{"arn:aws:s3:::pg-backups", "arn:aws:s3:::pg-backups/*"}
	if !reflect.DeepEqual(statement.Resource, expectedResources) {
		t.Fatalf("unexpected resources: %v", statement.Resource)
	}
	expectedPrincipals := []string{
		"arn:aws:iam:::user/p1234567:ALLOWED",
		"arn:aws:iam:::user/p1234567:CONTROLLER",
	}
	if !reflect.DeepEqual(statement.NotPrincipal["AWS"], expectedPrincipals) {
		t.Fatalf("unexpected principals: %v", statement.NotPrincipal["AWS"])
	}
	if !reflect.DeepEqual(allowedKeys, []string{"ALLOWED"}) {
		t.Fatalf("input allowlist was modified: %v", allowedKeys)
	}
}

func TestPoliciesEqual(t *testing.T) {
	policy := newBucketPolicy("pg-backups", "1234567", "CONTROLLER", []string{"ALLOWED"})
	equal := newBucketPolicy("pg-backups", "1234567", "CONTROLLER", []string{"ALLOWED"})
	if !policiesEqual(policy, equal) {
		t.Fatal("expected identical policies to be equal")
	}

	equal.Statement[0].NotPrincipal["AWS"][0] = "arn:aws:iam:::user/p1234567:OTHER"
	if policiesEqual(policy, equal) {
		t.Fatal("expected changed principals to be unequal")
	}
	if policiesEqual(nil, policy) || policiesEqual(policy, nil) {
		t.Fatal("expected nil and non-nil policies to be unequal")
	}
	if !policiesEqual(nil, nil) {
		t.Fatal("expected two nil policies to be equal")
	}
}
