package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	objectstoragev1alpha1 "github.com/bakseter/hetzner-operator/api/v1alpha1"
	"github.com/bakseter/hetzner-operator/internal/s3"
)

const bucketFinalizer = "objectstorage.hetzner.bakseter.no/bucket"

type BucketReconciler struct {
	client.Client
	APIReader   client.Reader
	NewS3Client func(endpoint, location string, creds s3.Credentials) (s3.Client, error)
	Now         func() time.Time
}

// +kubebuilder:rbac:groups=objectstorage.hetzner.bakseter.no,resources=buckets,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=objectstorage.hetzner.bakseter.no,resources=buckets/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=objectstorage.hetzner.bakseter.no,resources=buckets/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get

func (r *BucketReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	bucket := &objectstoragev1alpha1.Bucket{}
	if err := r.Get(ctx, req.NamespacedName, bucket); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !bucket.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, bucket)
	}

	if !controllerutil.ContainsFinalizer(bucket, bucketFinalizer) {
		controllerutil.AddFinalizer(bucket, bucketFinalizer)
		if err := r.Update(ctx, bucket); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{Requeue: true}, nil
	}

	s3Client, err := r.s3Client(ctx, bucket)
	if err != nil {
		return r.fail(ctx, bucket, "CredentialsError", err)
	}

	exists, actualLocation, err := s3Client.BucketExists(ctx, bucket.Spec.Name, bucket.Spec.Location)
	if err != nil {
		return r.fail(ctx, bucket, "S3Error", fmt.Errorf("check bucket: %w", err))
	}
	if exists && actualLocation != bucket.Spec.Location {
		return r.fail(ctx, bucket, "LocationMismatch", fmt.Errorf("bucket %q exists in location %q, not %q", bucket.Spec.Name, actualLocation, bucket.Spec.Location))
	}
	if !exists {
		logger.Info("Creating bucket", "bucket", bucket.Spec.Name, "location", bucket.Spec.Location)
		if err := s3Client.CreateBucket(ctx, bucket.Spec.Name, bucket.Spec.Location); err != nil {
			return r.fail(ctx, bucket, "CreateFailed", fmt.Errorf("create bucket: %w", err))
		}
	}

	statusPatch := client.MergeFrom(bucket.DeepCopy())
	bucket.Status.Ready = true
	bucket.Status.Endpoint = fmt.Sprintf("https://%s.your-objectstorage.com", bucket.Spec.Location)
	bucket.Status.ObservedGeneration = bucket.Generation
	meta.SetStatusCondition(&bucket.Status.Conditions, metav1.Condition{
		Type:               "Ready",
		Status:             metav1.ConditionTrue,
		ObservedGeneration: bucket.Generation,
		Reason:             "Reconciled",
		Message:            "Bucket exists",
		LastTransitionTime: metav1.NewTime(r.now()),
	})
	if err := r.Status().Patch(ctx, bucket, statusPatch); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 5 * time.Minute}, nil
}

func (r *BucketReconciler) reconcileDelete(ctx context.Context, bucket *objectstoragev1alpha1.Bucket) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(bucket, bucketFinalizer) {
		return ctrl.Result{}, nil
	}
	if bucket.Spec.DeletionPolicy != objectstoragev1alpha1.DeletionPolicyDelete {
		controllerutil.RemoveFinalizer(bucket, bucketFinalizer)
		return ctrl.Result{}, r.Update(ctx, bucket)
	}

	s3Client, err := r.s3Client(ctx, bucket)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := s3Client.DeleteBucket(ctx, bucket.Spec.Name, bucket.Spec.Location); err != nil {
		log.FromContext(ctx).Error(err, "Bucket deletion failed; empty the bucket manually before retrying", "bucket", bucket.Spec.Name)
		return ctrl.Result{}, err
	}
	controllerutil.RemoveFinalizer(bucket, bucketFinalizer)
	return ctrl.Result{}, r.Update(ctx, bucket)
}

func (r *BucketReconciler) s3Client(ctx context.Context, bucket *objectstoragev1alpha1.Bucket) (s3.Client, error) {
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	ref := bucket.Spec.CredentialsSecretRef
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: bucket.Namespace, Name: ref.Name}
	if err := reader.Get(ctx, key, secret); err != nil {
		return nil, fmt.Errorf("get credentials Secret %s: %w", key, err)
	}
	accessKeyKey := ref.AccessKeyKey
	if accessKeyKey == "" {
		accessKeyKey = "access-key"
	}
	secretKeyKey := ref.SecretKeyKey
	if secretKeyKey == "" {
		secretKeyKey = "secret-key"
	}
	accessKey := string(secret.Data[accessKeyKey])
	secretKey := string(secret.Data[secretKeyKey])
	if accessKey == "" || secretKey == "" {
		return nil, fmt.Errorf("Secret %s must contain non-empty %q and %q keys", key, accessKeyKey, secretKeyKey)
	}
	endpoint := bucket.Spec.Location + ".your-objectstorage.com"
	newClient := r.NewS3Client
	if newClient == nil {
		newClient = func(endpoint, location string, creds s3.Credentials) (s3.Client, error) {
			return s3.New(endpoint, location, creds)
		}
	}
	return newClient(endpoint, bucket.Spec.Location, s3.Credentials{AccessKey: accessKey, SecretKey: secretKey})
}

func (r *BucketReconciler) fail(ctx context.Context, bucket *objectstoragev1alpha1.Bucket, reason string, cause error) (ctrl.Result, error) {
	statusPatch := client.MergeFrom(bucket.DeepCopy())
	bucket.Status.Ready = false
	bucket.Status.Endpoint = ""
	bucket.Status.ObservedGeneration = bucket.Generation
	meta.SetStatusCondition(&bucket.Status.Conditions, metav1.Condition{
		Type:               "Ready",
		Status:             metav1.ConditionFalse,
		ObservedGeneration: bucket.Generation,
		Reason:             reason,
		Message:            cause.Error(),
		LastTransitionTime: metav1.NewTime(r.now()),
	})
	if err := r.Status().Patch(ctx, bucket, statusPatch); err != nil {
		return ctrl.Result{}, errors.Join(cause, err)
	}
	return ctrl.Result{}, cause
}

func (r *BucketReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *BucketReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&objectstoragev1alpha1.Bucket{}).
		Complete(r)
}
