package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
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
	"github.com/bakseter/hetzner-operator/internal/s3"
)

type fakeS3Client struct {
	exists         bool
	actualLocation string
	existsErr      error
	createErr      error
	deleteErr      error
	created        int
	deleted        int
}

func (f *fakeS3Client) BucketExists(context.Context, string, string) (bool, string, error) {
	return f.exists, f.actualLocation, f.existsErr
}

func (f *fakeS3Client) CreateBucket(context.Context, string, string) error {
	f.created++
	return f.createErr
}

func (f *fakeS3Client) DeleteBucket(context.Context, string, string) error {
	f.deleted++
	return f.deleteErr
}

func TestReconcileCreatesBucket(t *testing.T) {
	s3Client := &fakeS3Client{}
	reconciler, k8sClient := newTestReconciler(t, s3Client, newBucket(), newSecret())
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
	reconciler, _ := newTestReconciler(t, s3Client, bucket, newSecret())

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
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket, newSecret())

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err == nil {
		t.Fatal("expected location mismatch error")
	}
	stored := getBucket(t, k8sClient)
	condition := meta.FindStatusCondition(stored.Status.Conditions, "Ready")
	if condition == nil || condition.Reason != "LocationMismatch" {
		t.Fatalf("unexpected Ready condition: %#v", condition)
	}
}

func TestReconcileReportsMissingCredentials(t *testing.T) {
	s3Client := &fakeS3Client{}
	bucket := newBucket()
	controllerutil.AddFinalizer(bucket, bucketFinalizer)
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket)

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err == nil {
		t.Fatal("expected credentials error")
	}
	stored := getBucket(t, k8sClient)
	condition := meta.FindStatusCondition(stored.Status.Conditions, "Ready")
	if condition == nil || condition.Reason != "CredentialsError" {
		t.Fatalf("unexpected Ready condition: %#v", condition)
	}
}

func TestDeleteRetainsBucket(t *testing.T) {
	s3Client := &fakeS3Client{}
	bucket := newBucket()
	controllerutil.AddFinalizer(bucket, bucketFinalizer)
	now := metav1.Now()
	bucket.DeletionTimestamp = &now
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket, newSecret())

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
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket, newSecret())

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
	reconciler, k8sClient := newTestReconciler(t, s3Client, bucket, newSecret())

	if _, err := reconciler.Reconcile(context.Background(), reconcileRequest()); err == nil {
		t.Fatal("expected delete error")
	}
	stored := getBucket(t, k8sClient)
	if !controllerutil.ContainsFinalizer(stored, bucketFinalizer) {
		t.Fatal("finalizer was removed after failed deletion")
	}
}

func newTestReconciler(t *testing.T, s3Client s3.Client, objects ...client.Object) (*BucketReconciler, client.Client) {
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
		NewS3Client: func(_, _ string, _ s3.Credentials) (s3.Client, error) {
			return s3Client, nil
		},
		Now: func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
	}
	return reconciler, k8sClient
}

func newBucket() *objectstoragev1alpha1.Bucket {
	return &objectstoragev1alpha1.Bucket{
		ObjectMeta: metav1.ObjectMeta{Name: "pg", Namespace: "default", Generation: 1},
		Spec: objectstoragev1alpha1.BucketSpec{
			Name:                 "pg-backups",
			Location:             "fsn1",
			CredentialsSecretRef: objectstoragev1alpha1.SecretReference{Name: "hetzner-s3"},
			DeletionPolicy:       objectstoragev1alpha1.DeletionPolicyRetain,
		},
	}
}

func newSecret() *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "hetzner-s3", Namespace: "default"},
		Data: map[string][]byte{
			"access-key": []byte("access"),
			"secret-key": []byte("secret"),
		},
	}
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
