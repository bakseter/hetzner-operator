package bucket

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	objectstoragev1alpha1 "github.com/bakseter/hetzner-operator/api/v1alpha1"
	"github.com/bakseter/hetzner-operator/internal/environment"
)

type fakeS3Client struct {
	exists         bool
	actualLocation string
	existsErr      error
	createErr      error
	deleteErr      error
	policy         *BucketPolicy
	getPolicyErr   error
	setPolicyErr   error
	created        int
	deleted        int
	setPolicyCalls int
}

func (f *fakeS3Client) bucketExists(context.Context, string, string) (bool, string, error) {
	return f.exists, f.actualLocation, f.existsErr
}

func (f *fakeS3Client) createBucket(context.Context, string, string) error {
	f.created++
	return f.createErr
}

func (f *fakeS3Client) deleteBucket(context.Context, string, string) error {
	f.deleted++
	return f.deleteErr
}

func (f *fakeS3Client) getBucketPolicy(context.Context, string) (*BucketPolicy, error) {
	if f.policy == nil {
		return nil, f.getPolicyErr
	}
	policy := *f.policy
	return &policy, f.getPolicyErr
}

func (f *fakeS3Client) setBucketPolicy(_ context.Context, _ string, policy BucketPolicy) error {
	f.setPolicyCalls++
	if f.setPolicyErr != nil {
		return f.setPolicyErr
	}
	if len(policy.Statement) == 0 {
		f.policy = nil
	} else {
		f.policy = &policy
	}
	return nil
}

func TestReconcileCreatesBucket(t *testing.T) {
	s3Client := &fakeS3Client{}
	reconciler, k8sClient := newTestReconciler(t, s3Client, newBucket())
	request := reconcileRequest()

	if _, err := reconciler.Reconcile(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Reconcile(context.Background(), request); err != nil {
		t.Fatal(err)
	}

	bucket := getBucket(t, k8sClient)
	if !bucket.Status.Ready {
		t.Fatal("bucket is not ready")
	}
	if s3Client.created != 1 {
		t.Fatalf("expected one create call, got %d", s3Client.created)
	}
	if bucket.Status.Endpoint != "https://fsn1.your-objectstorage.com" {
		t.Fatalf("unexpected endpoint %q", bucket.Status.Endpoint)
	}
	condition := meta.FindStatusCondition(bucket.Status.Conditions, "Ready")
	if condition == nil || condition.Status != metav1.ConditionTrue {
		t.Fatalf("unexpected Ready condition: %#v", condition)
	}
}

func TestReconcileDoesNotRecreateExistingBucket(t *testing.T) {
	s3Client := &fakeS3Client{exists: true, actualLocation: "fsn1"}
	bucket := newBucket()
	controllerutil.AddFinalizer(bucket, bucketFinalizer)
	reconciler, _ := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}
	if s3Client.created != 0 {
		t.Fatalf("expected no create calls, got %d", s3Client.created)
	}
}

func TestReconcileRejectsLocationMismatch(t *testing.T) {
	s3Client := &fakeS3Client{exists: true, actualLocation: "nbg1"}
	bucket := newBucket()
	controllerutil.AddFinalizer(bucket, bucketFinalizer)
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err == nil {
		t.Fatal("expected location mismatch error")
	}
	stored := getBucket(t, k8sClient)
	condition := meta.FindStatusCondition(stored.Status.Conditions, "Ready")
	if condition == nil || condition.Reason != "LocationMismatch" {
		t.Fatalf("unexpected Ready condition: %#v", condition)
	}
}

func TestReconcileCreatesAccessControlPolicy(t *testing.T) {
	s3Client := &fakeS3Client{exists: true, actualLocation: "fsn1"}
	bucket := newBucketWithFinalizer()
	bucket.Spec.AccessControl = &objectstoragev1alpha1.AccessControl{
		ProjectID:         "1234567",
		AllowedAccessKeys: []string{"ALLOWEDKEY"},
	}
	reconciler, _ := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}
	if s3Client.setPolicyCalls != 1 {
		t.Fatalf("expected one policy write, got %d", s3Client.setPolicyCalls)
	}
	if s3Client.policy == nil || len(s3Client.policy.Statement) != 1 {
		t.Fatalf("expected one managed statement, got %#v", s3Client.policy)
	}

	statement := s3Client.policy.Statement[0]
	expectedARNs := []string{
		"arn:aws:iam:::user/p1234567:ALLOWEDKEY",
		"arn:aws:iam:::user/p1234567:my-access-key",
	}
	if !reflect.DeepEqual(statement.NotPrincipal["AWS"], expectedARNs) {
		t.Fatalf("unexpected allowed principals: %v", statement.NotPrincipal["AWS"])
	}

	// A second reconciliation with the stored policy must be a no-op.
	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}
	if s3Client.setPolicyCalls != 1 {
		t.Fatalf("expected equal policy not to be rewritten, got %d writes", s3Client.setPolicyCalls)
	}
}

func TestReconcileUpdatesAccessControlPolicy(t *testing.T) {
	s3Client := &fakeS3Client{exists: true, actualLocation: "fsn1"}
	bucket := newBucketWithFinalizer()
	bucket.Spec.AccessControl = &objectstoragev1alpha1.AccessControl{ProjectID: "1234567"}
	reconciler, _ := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}

	stored := getBucket(t, reconciler.Client)
	stored.Spec.AccessControl.AllowedAccessKeys = []string{"NEWKEY"}
	if err := reconciler.Update(context.Background(), stored); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}

	if s3Client.setPolicyCalls != 2 {
		t.Fatalf("expected updated policy to be written, got %d writes", s3Client.setPolicyCalls)
	}
	statement := s3Client.policy.Statement[0]
	if !reflect.DeepEqual(statement.NotPrincipal["AWS"], []string{
		"arn:aws:iam:::user/p1234567:NEWKEY",
		"arn:aws:iam:::user/p1234567:my-access-key",
	}) {
		t.Fatalf("updated principals not applied: %v", statement.NotPrincipal["AWS"])
	}
}

func TestReconcileReplacesExistingPolicy(t *testing.T) {
	s3Client := &fakeS3Client{
		exists:         true,
		actualLocation: "fsn1",
		policy: &BucketPolicy{
			Version: bucketPolicyVersion,
			Statement: []PolicyStatement{
				{Sid: "Existing", Effect: "Allow", Action: "s3:GetObject"},
			},
		},
	}
	bucket := newBucketWithFinalizer()
	bucket.Spec.AccessControl = &objectstoragev1alpha1.AccessControl{ProjectID: "1234567"}
	reconciler, _ := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}
	if len(s3Client.policy.Statement) != 1 || s3Client.policy.Statement[0].Sid != "DenyAllUsersButAllowedList" {
		t.Fatalf("expected existing policy to be replaced: %#v", s3Client.policy)
	}
}

func TestReconcileRemovesPolicyWhenAccessControlIsDisabled(t *testing.T) {
	s3Client := &fakeS3Client{
		exists:         true,
		actualLocation: "fsn1",
		policy:         newBucketPolicy("pg-backups", "1234567", "my-access-key", nil),
	}
	reconciler, _ := newTestReconciler(t, s3Client, newBucketWithFinalizer())

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}
	if s3Client.setPolicyCalls != 1 {
		t.Fatalf("expected one policy deletion, got %d writes", s3Client.setPolicyCalls)
	}
	if s3Client.policy != nil {
		t.Fatalf("expected policy to be removed, got %#v", s3Client.policy)
	}
}

func TestReconcileDoesNotMarkReadyWhenPolicyFails(t *testing.T) {
	tests := []struct {
		name         string
		getPolicyErr error
		setPolicyErr error
		reason       string
	}{
		{name: "get policy", getPolicyErr: errors.New("get failed"), reason: "GetPolicyFailed"},
		{name: "set policy", setPolicyErr: errors.New("set failed"), reason: "SetPolicyFailed"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s3Client := &fakeS3Client{
				exists:         true,
				actualLocation: "fsn1",
				getPolicyErr:   test.getPolicyErr,
				setPolicyErr:   test.setPolicyErr,
			}
			bucket := newBucketWithFinalizer()
			bucket.Spec.AccessControl = &objectstoragev1alpha1.AccessControl{ProjectID: "1234567"}
			reconciler, k8sClient := newTestReconciler(t, s3Client, bucket)

			if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err == nil {
				t.Fatal("expected policy error")
			}
			stored := getBucket(t, k8sClient)
			condition := meta.FindStatusCondition(stored.Status.Conditions, "Ready")
			if stored.Status.Ready || condition == nil || condition.Status != metav1.ConditionFalse || condition.Reason != test.reason {
				t.Fatalf("unexpected Ready status: ready=%v condition=%#v", stored.Status.Ready, condition)
			}
		})
	}
}

func TestReconcileRejectsInvalidAccessControlBeforeS3Changes(t *testing.T) {
	tests := []struct {
		name          string
		accessControl *objectstoragev1alpha1.AccessControl
	}{
		{
			name:          "empty project ID",
			accessControl: &objectstoragev1alpha1.AccessControl{},
		},
		{
			name: "non-numeric project ID",
			accessControl: &objectstoragev1alpha1.AccessControl{
				ProjectID: "project",
			},
		},
		{
			name: "whitespace project ID",
			accessControl: &objectstoragev1alpha1.AccessControl{
				ProjectID: " ",
			},
		},
		{
			name: "empty access key",
			accessControl: &objectstoragev1alpha1.AccessControl{
				ProjectID:         "1234567",
				AllowedAccessKeys: []string{""},
			},
		},
		{
			name: "whitespace access key",
			accessControl: &objectstoragev1alpha1.AccessControl{
				ProjectID:         "1234567",
				AllowedAccessKeys: []string{" "},
			},
		},
		{
			name: "padded access key",
			accessControl: &objectstoragev1alpha1.AccessControl{
				ProjectID:         "1234567",
				AllowedAccessKeys: []string{" KEY"},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s3Client := &fakeS3Client{}
			bucket := newBucketWithFinalizer()
			bucket.Spec.AccessControl = test.accessControl
			reconciler, k8sClient := newTestReconciler(t, s3Client, bucket)

			if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err == nil {
				t.Fatal("expected invalid access control error")
			}
			if s3Client.created != 0 || s3Client.setPolicyCalls != 0 {
				t.Fatalf("invalid spec caused S3 changes: created=%d policyWrites=%d", s3Client.created, s3Client.setPolicyCalls)
			}
			condition := meta.FindStatusCondition(getBucket(t, k8sClient).Status.Conditions, "Ready")
			if condition == nil || condition.Reason != "InvalidAccessControl" {
				t.Fatalf("unexpected Ready condition: %#v", condition)
			}
		})
	}
}

func TestDeleteRetainsBucket(t *testing.T) {
	s3Client := &fakeS3Client{}
	bucket := newBucket()
	controllerutil.AddFinalizer(bucket, bucketFinalizer)
	now := metav1.Now()
	bucket.DeletionTimestamp = &now
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}
	if s3Client.deleted != 0 {
		t.Fatalf("expected no delete calls, got %d", s3Client.deleted)
	}
	assertBucketDeleted(t, k8sClient)
}

func TestDeleteRemovesBucket(t *testing.T) {
	s3Client := &fakeS3Client{}
	bucket := newBucket()
	bucket.Spec.DeletionPolicy = objectstoragev1alpha1.DeletionPolicyDelete
	controllerutil.AddFinalizer(bucket, bucketFinalizer)
	now := metav1.Now()
	bucket.DeletionTimestamp = &now
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatal(err)
	}
	if s3Client.deleted != 1 {
		t.Fatalf("expected one delete call, got %d", s3Client.deleted)
	}
	assertBucketDeleted(t, k8sClient)
}

func TestDeleteKeepsFinalizerOnFailure(t *testing.T) {
	s3Client := &fakeS3Client{deleteErr: errors.New("bucket not empty")}
	bucket := newBucket()
	bucket.Spec.DeletionPolicy = objectstoragev1alpha1.DeletionPolicyDelete

	controllerutil.AddFinalizer(bucket, bucketFinalizer)

	now := metav1.Now()
	bucket.DeletionTimestamp = &now
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err == nil {
		t.Fatal("expected delete error")
	}

	stored := getBucket(t, k8sClient)
	if !controllerutil.ContainsFinalizer(stored, bucketFinalizer) {
		t.Fatal("finalizer was removed after failed deletion")
	}
}

func newTestReconciler(t *testing.T, s3Client S3Client, objects ...client.Object) (*BucketReconciler, client.Client) {
	t.Helper()

	scheme := runtime.NewScheme()

	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	if err := objectstoragev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	k8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objects...).
		WithStatusSubresource(&objectstoragev1alpha1.Bucket{}).
		WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				return c.Update(ctx, obj)
			},
		}).
		Build()
	reconciler := &BucketReconciler{
		Client: k8sClient,
		NewS3Client: func(_, _ string, _ S3Credentials) (S3Client, error) {
			return s3Client, nil
		},
		Environment: &environment.Environment{
			S3AccessKey: "my-access-key",
			S3SecretKey: "my-secret-key",
		},
		Now: func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
	}

	return reconciler, k8sClient
}

func newBucket() *objectstoragev1alpha1.Bucket {
	return &objectstoragev1alpha1.Bucket{
		ObjectMeta: metav1.ObjectMeta{Name: "pg", Namespace: "default", Generation: 1},
		Spec: objectstoragev1alpha1.BucketSpec{
			Name:           "pg-backups",
			Location:       "fsn1",
			DeletionPolicy: objectstoragev1alpha1.DeletionPolicyRetain,
		},
	}
}

func newBucketWithFinalizer() *objectstoragev1alpha1.Bucket {
	bucket := newBucket()
	controllerutil.AddFinalizer(bucket, bucketFinalizer)
	return bucket
}

func reconcileRequest() ctrl.Request {
	return ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "default", Name: "pg"}}
}

func assertBucketDeleted(t *testing.T, k8sClient client.Client) {
	t.Helper()

	bucket := &objectstoragev1alpha1.Bucket{}

	err := k8sClient.Get(context.Background(), reconcileRequest().NamespacedName, bucket)
	if !apierrors.IsNotFound(err) {
		t.Fatalf("expected bucket to be deleted, got %v", err)
	}
}

func getBucket(t *testing.T, k8sClient client.Client) *objectstoragev1alpha1.Bucket {
	t.Helper()

	bucket := &objectstoragev1alpha1.Bucket{}

	if err := k8sClient.Get(context.Background(), reconcileRequest().NamespacedName, bucket); err != nil {
		t.Fatal(err)
	}

	return bucket
}
